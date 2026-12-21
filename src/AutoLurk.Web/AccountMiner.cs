using System.Runtime;
using System.Runtime.CompilerServices;
using System.Text.RegularExpressions;
using AutoLurk.Core;
using AutoLurk.Core.Mining;
using AutoLurk.Core.Models;
using System.Text.Json.Nodes;
using AutoLurk.Core.Settings;
using AutoLurk.Core.Twitch;

namespace AutoLurk.Web;

/// <summary>Mines for one Twitch account, with its own settings, files and thread.</summary>
public sealed partial class AccountMiner : IDisposable
{
    private const int MaxLogEntries = 500;
    private const int MaxHistoryEntries = 500;
    private static readonly TimeSpan MinRestartDelay = TimeSpan.FromMinutes(1);
    private static readonly TimeSpan MaxRestartDelay = TimeSpan.FromMinutes(15);
    private static readonly TimeSpan AlertInterval = TimeSpan.FromSeconds(30);
    private static readonly TimeSpan ApplyDelay = TimeSpan.FromSeconds(1);
    private static readonly TimeSpan ShutdownTimeout = TimeSpan.FromSeconds(8);
    private static readonly TimeSpan StatusMaxAge = TimeSpan.FromSeconds(10);
    private static readonly TimeSpan CompactionDelay = TimeSpan.FromMinutes(2);
    private static readonly Lock CompactionLock = new();
    private static Timer? _compaction;
    // The inventory is refreshed hourly, so this means an hour of failed updates.
    private static readonly TimeSpan StaleAfter = TimeSpan.FromHours(2);

    private readonly AccountPaths _paths;
    private readonly MinerThread _thread = new();
    private readonly Alerts _alerts;
    private readonly ILogger _logger;
    private readonly Miner _miner;
    private readonly Queue<LogEntry> _log;
    private readonly LogFile _logFile;
    private readonly List<ClaimedDrop> _history;
    private readonly List<EarnedPoints> _earned;
    private DateTimeOffset _runningSince = DateTimeOffset.UtcNow;
    private DateTimeOffset _loggedInSince = DateTimeOffset.UtcNow;
    private bool _loggedIn;
    private string? _error;
    private bool _stopped;
    private CancellationTokenSource? _applyTimer;
    private int _inventoryRevision;
    private int _historyRevision;
    private int _logRevision;
    private int _pointsRevision;
    private bool _compactionRequested;
    private StatusDto? _status;
    private long _statusWork;
    private long _statusBuiltAt;

    public AccountMiner(string id, AccountPaths paths, Func<string?> alertLabel, IHttpClientFactory httpFactory, ILoggerFactory loggerFactory)
    {
        Id = id;
        _paths = paths;
        Directory.CreateDirectory(paths.Directory);
        DeleteAccountCache(paths);
        _logger = loggerFactory.CreateLogger($"{typeof(AccountMiner).FullName}[{id}]");
        _alerts = new Alerts(paths.Notifications, alertLabel, httpFactory, loggerFactory.CreateLogger<Alerts>());
        _logFile = new LogFile(paths.Log, MaxLogEntries);
        _log = new Queue<LogEntry>(LoadLog());
        _history = JsonFile.Load(paths.History, JsonFile.Types.ListClaimedDrop);
        _miner = new Miner(SettingsStore.Load(paths.Settings), paths);
        _earned = JsonFile.Load(paths.Points, JsonFile.Types.ListEarnedPoints);
        _miner.Output += (_, message) => AddLog(message);
        _miner.InventoryChanged += (_, _) =>
        {
            _inventoryRevision++;
            CompactAfterFirstLoad();
        };
        _miner.PinChanged += (_, _) =>
        {
            _inventoryRevision++;
            SaveSettings();
        };
        _miner.DropClaimed += (_, drop) => OnDropClaimed(drop);
        _miner.PointsEarned += (_, earned) => OnPointsEarned(earned);
        _miner.StreakKept += (_, channel) => OnStreakKept(channel);
        _miner.OwnAvatarChanged += (_, url) =>
        {
            AvatarUrl = url;
            AvatarChanged?.Invoke(this, url);
        };
        _miner.ChannelsChanged += (_, _) =>
        {
            _inventoryRevision++;
            SaveSettings();
        };
        _miner.Login.Updated += (_, _) =>
        {
            if (_miner.Login.IsLoggedIn == _loggedIn)
                return;
            _loggedIn = _miner.Login.IsLoggedIn;
            if (!_loggedIn)
                return;
            _loggedInSince = DateTimeOffset.UtcNow;
            _alerts.HadLogin = true;
            if (_miner.Login.Username is { } username && username != Username)
            {
                Username = username;
                UsernameChanged?.Invoke(this, username);
            }
        };
    }

    public string Id { get; }

    /// <summary>The Twitch login of the account, kept after logging out.</summary>
    public string? Username { get; set; }

    public Alerts Alerts => _alerts;

    public event EventHandler<string>? UsernameChanged;

    /// <summary>The profile image URL of the account, kept after logging out.</summary>
    public string? AvatarUrl { get; set; }

    public event EventHandler<string>? AvatarChanged;

    public void Dispose() => _thread.Dispose();

    /// <summary>Binds the account that the request's route names, see Program.cs.</summary>
    public static ValueTask<AccountMiner?> BindAsync(HttpContext context) =>
        ValueTask.FromResult(context.Items[typeof(AccountMiner)] as AccountMiner);

    public async Task RunAsync(CancellationToken stoppingToken)
    {
        var mining = MineAsync(stoppingToken);
        try
        {
            using var timer = new PeriodicTimer(AlertInterval);
            while (await timer.WaitForNextTickAsync(stoppingToken))
            {
                try
                {
                    await _alerts.ProcessAsync(await _thread.InvokeAsync(AlertConditions), stoppingToken);
                }
                catch (Exception ex) when (!stoppingToken.IsCancellationRequested)
                {
                    _logger.LogError(ex, "Processing alerts failed");
                }
            }
        }
        catch (OperationCanceledException)
        {
        }
        await Task.WhenAny(mining, Task.Delay(ShutdownTimeout, CancellationToken.None));
    }

    private async Task MineAsync(CancellationToken stoppingToken)
    {
        var delay = MinRestartDelay;
        while (!stoppingToken.IsCancellationRequested)
        {
            var started = DateTimeOffset.UtcNow;
            try
            {
                using var cts = new CancellationTokenSource();
                using var registration = stoppingToken.Register(() => _thread.Post(_ => cts.Cancel(), null));
                await await _thread.InvokeAsync(() =>
                {
                    _runningSince = started;
                    _stopped = false;
                    return _miner.RunAsync(cts.Token);
                });
                return;
            }
            catch (Exception ex)
            {
                _logger.LogError(ex, "Mining stopped");
                if (await _thread.InvokeAsync(() => _miner.LastUpdated > started))
                    delay = MinRestartDelay;
                await _thread.InvokeAsync(() =>
                {
                    _error = ex.Message;
                    _stopped = true;
                    _runningSince = DateTimeOffset.UtcNow;
                    AddLog($"Mining stopped, restarting in {delay.TotalMinutes:0} minutes: {ex.Message}");
                });
            }
            try
            {
                await Task.Delay(delay, stoppingToken);
            }
            catch (OperationCanceledException)
            {
                return;
            }
            delay = delay * 2 < MaxRestartDelay ? delay * 2 : MaxRestartDelay;
        }
    }

    private void ClearResolvedError()
    {
        if (!_stopped && _miner.LastUpdated > _runningSince)
            _error = null;
    }

    private List<AlertCondition> AlertConditions()
    {
        ClearResolvedError();
        var conditions = new List<AlertCondition>();
        if (_miner.Login.IsLoginPending && _alerts.HadLogin)
            conditions.Add(new("login", false, AlertType.Login, new Alert("Twitch login needed", "Mining is paused until you log in again.", Urgent: true)));
        if (_error is not null)
            conditions.Add(new("error", false, AlertType.Error, new Alert("Mining stopped", _error, Urgent: true)));
        if (IsStale)
            conditions.Add(new("stale", false, AlertType.Stale, new Alert("No connection to Twitch", "Campaigns could not be updated for over an hour.", Urgent: true)));
        if (_miner.DropPausedOutside)
        {
            var names = string.Join(", ", _miner.OutsideWatching.Where(o => o.Kind == OutsideKind.Points).Select(o => o.Name));
            conditions.Add(new("outside", false, AlertType.Outside, new Alert(
                "Drop progress paused", $"{names} is open outside AutoLurk. Twitch counts drops on only one stream, so close it to continue.")));
        }
        foreach (var item in DtoMapper.Attention(_miner))
        {
            var (type, title) = item.Kind == AttentionKind.ClaimReward
                ? (AlertType.ClaimReward, "Claim your reward on Twitch")
                : (AlertType.LinkAccount, "Link your account to claim a drop");
            conditions.Add(new(item.DropId, true, type, new Alert(title, $"{item.Rewards} ({item.Campaign}, {item.Game})", item.Url)));
        }
        return conditions;
    }

    private bool IsStale
    {
        get
        {
            if (_miner.Settings.Paused || (!_miner.Login.IsLoggedIn && (_miner.Login.IsLoginPending || !_alerts.HadLogin)))
                return false;
            var now = DateTimeOffset.UtcNow;
            return now - _runningSince > StaleAfter
                && now - _loggedInSince > StaleAfter
                && (_miner.LastUpdated is not { } updated || now - updated > StaleAfter);
        }
    }

    private void AddLog(string message)
    {
        _logger.LogInformation("{Message}", message);
        var entry = new LogEntry(DateTimeOffset.UtcNow, message);
        _log.Enqueue(entry);
        if (_log.Count > MaxLogEntries)
            _log.Dequeue();
        _logRevision++;
        try
        {
            _logFile.Append(entry, _log);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            _logger.LogWarning("Saving the log failed: {Error}", ex.Message);
        }
    }

    private static void DeleteAccountCache(AccountPaths paths)
    {
        try
        {
            Directory.Delete(Path.Combine(paths.Directory, "cache"), recursive: true);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
        }
    }

    private List<LogEntry> LoadLog()
    {
        try
        {
            return _logFile.Load();
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            _logger.LogWarning("Loading the log failed: {Error}", ex.Message);
            return [];
        }
    }

    private void OnDropClaimed(TimedDrop drop)
    {
        _inventoryRevision++;
        if (_history.Any(h => h.Id == drop.Id))
            return;
        var claimed = new ClaimedDrop
        {
            Id = drop.Id,
            ClaimedAt = DateTimeOffset.UtcNow,
            Game = drop.Campaign.Game.Name,
            Campaign = drop.Campaign.Name,
            Rewards = drop.RewardsText(),
            ImageUrl = drop.Benefits.FirstOrDefault()?.ImageUrl ?? "",
        };
        _history.Insert(0, claimed);
        if (_history.Count > MaxHistoryEntries)
            _history.RemoveAt(_history.Count - 1);
        _historyRevision++;
        _alerts.QueueClaim(new Alert("Drop claimed", $"{claimed.Rewards} ({claimed.Game})"));
        TrySave(() => JsonFile.Save(_paths.History, _history, JsonFile.Types.ListClaimedDrop));
    }

    private void OnPointsEarned(PointsEarned earned)
    {
        var entry = EarnedEntry(earned.ChannelId, earned.Login, earned.Name);
        entry.Reasons[earned.Reason] = entry.Reasons.GetValueOrDefault(earned.Reason) + earned.Points;
        SavePoints();
    }

    private void OnStreakKept(Channel channel)
    {
        EarnedEntry(channel.Id, channel.Login, channel.Name).StreaksKept++;
        SavePoints();
    }

    private EarnedPoints EarnedEntry(long channelId, string login, string name)
    {
        var now = DateTimeOffset.UtcNow;
        var entry = _earned.FirstOrDefault(e => e.ChannelId == channelId);
        if (entry is null)
        {
            entry = new EarnedPoints { ChannelId = channelId, FirstEarned = now };
            _earned.Add(entry);
        }
        entry.Login = login;
        entry.Name = name;
        entry.LastEarned = now;
        return entry;
    }

    private void SavePoints()
    {
        _pointsRevision++;
        TrySave(() => JsonFile.Save(_paths.Points, _earned, JsonFile.Types.ListEarnedPoints));
    }

    private void SaveSettings() => TrySave(() => SettingsStore.Save(_paths.Settings, _miner.Settings));

    private void TrySave(Action save)
    {
        try
        {
            save();
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            AddLog($"Saving failed: {ex.Message}");
        }
    }

    public Task PingAsync() => _thread.InvokeAsync(() => { });

    public Task<AccountDto> GetSummaryAsync() => _thread.InvokeAsync(() => new AccountDto(
        Id,
        _miner.Login.Username ?? Username,
        _miner.Login.IsLoggedIn,
        GetStatus().State,
        AvatarUrl));

    /// <summary>Revokes the login, so that a removed account leaves no valid token behind.</summary>
    public async Task RevokeLoginAsync()
    {
        try
        {
            await (await _thread.InvokeAsync(() => _miner.Login.IsLoggedIn ? _miner.RevokeLoginAsync() : Task.CompletedTask))
                .WaitAsync(TimeSpan.FromSeconds(10));
        }
        catch (Exception ex)
        {
            _logger.LogWarning("Logging out failed: {Error}", ex.Message);
        }
    }

    /// <summary>
    /// The first inventory load leaves a large, mostly empty heap that background collections don't compact.
    /// Accounts loading close together share one compaction.
    /// </summary>
    private void CompactAfterFirstLoad()
    {
        if (_compactionRequested)
            return;
        _compactionRequested = true;
        lock (CompactionLock)
        {
            _compaction ??= new Timer(_ => Compact());
            _compaction.Change(CompactionDelay, Timeout.InfiniteTimeSpan);
        }
    }

    private static void Compact()
    {
        GCSettings.LargeObjectHeapCompactionMode = GCLargeObjectHeapCompactionMode.CompactOnce;
        GC.Collect(GC.MaxGeneration, GCCollectionMode.Aggressive, blocking: true, compacting: true);
    }

    public Task<StatusDto> GetStatusAsync() => _thread.ReadAsync(GetStatus);

    /// <summary>Reuses the last status while no miner work has run, rebuilding it now and then for time-based fields.</summary>
    private StatusDto GetStatus()
    {
        if (_status is not null && _thread.Work == _statusWork && Environment.TickCount64 - _statusBuiltAt < StatusMaxAge.TotalMilliseconds)
            return _status;
        _status = BuildStatus();
        _statusWork = _thread.Work;
        _statusBuiltAt = Environment.TickCount64;
        return _status;
    }

    private StatusDto BuildStatus()
    {
        ClearResolvedError();
        var (state, text) =
            _stopped ? (MinerActivity.Error, "Mining stopped")
            : _miner.Login.IsLoginPending ? (MinerActivity.Idle, "Login needed")
            : (_miner.Activity, _miner.Status);
        return new StatusDto(
            state,
            text,
            _miner.Settings.Paused,
            _miner.LastUpdated,
            _error ?? (IsStale ? "Campaigns could not be updated for over an hour." : null),
            DtoMapper.Login(_miner),
            DtoMapper.Progress(_miner.Progress.Drop),
            _miner.Pinned is { } pinned ? new PinDto(pinned.Id, pinned.Name, pinned.Game.Name) : null,
            DtoMapper.Attention(_miner),
            _miner.ChannelList
                .Concat(_miner.Watched.Select(w => w.Channel).Where(c => !_miner.ChannelList.Contains(c)))
                .Select(c => DtoMapper.Channel(c, _miner))
                .ToList(),
            _miner.Watched.Select(w => DtoMapper.Channel(w.Channel, _miner)).ToList(),
            _miner.Points.Channels.Select(p => DtoMapper.Channel(p.Channel, _miner)).ToList(),
            _miner.OutsideWatching.Select(OutsideWatch).ToList(),
            _miner.DropPausedOutside,
            _miner.Websockets.Select(w => new WebsocketDto(w.Number, w.Status, w.TopicCount)).ToList(),
            _inventoryRevision,
            _historyRevision,
            _logRevision,
            _pointsRevision);
    }

    private OutsideWatchDto OutsideWatch(OutsideWatch watch)
    {
        var channel = _miner.ChannelList.FirstOrDefault(c => c.Id == watch.ChannelId)
            ?? _miner.Points.Get(watch.ChannelId)?.Channel;
        return new(
            watch.ChannelId,
            watch.Login,
            watch.Name,
            watch.Kind,
            DtoMapper.Avatar(watch.Login, _miner),
            channel is null ? null : DtoMapper.Channel(channel, _miner),
            _miner.Settings.PointsChannels.Any(c => c.Id == watch.ChannelId));
    }

    public Task<List<CampaignDto>> GetCampaignsAsync() => _thread.InvokeAsync(() =>
        _miner.Inventory
            .Where(c => c.RequiredMinutes > 0)
            .OrderByDescending(c => c.IsPinned)
            .Select(c => DtoMapper.Campaign(c, _miner.Settings))
            .ToList());

    public Task<List<ClaimedDrop>> GetHistoryAsync() => _thread.InvokeAsync(() => _history.ToList());

    public Task<List<EarnedPointsDto>> GetEarnedPointsAsync() => _thread.InvokeAsync(() =>
        _earned.Select(e => DtoMapper.Earned(e, _miner)).OrderByDescending(e => e.Total).ToList());

    public Task<List<LogEntry>> GetLogAsync() => _thread.InvokeAsync(() => _log.ToList());

    public Task<SettingsResponse> GetSettingsAsync() => _thread.InvokeAsync(() =>
    {
        var settings = _miner.Settings;
        return new SettingsResponse(
            new SettingsDto(
                settings.MineBadges,
                settings.MineEmotes,
                settings.MineGameItems,
                settings.AvailableDropsCheck,
                settings.PriorityMode,
                settings.Priority.ToList(),
                settings.Exclude.ToList(),
                settings.BadgeChannels.Select(DtoMapper.ChannelEntry).ToList(),
                settings.PointsChannels.Select(PointsChannelOptionsDto).ToList(),
                settings.SearchIntervalMinutes,
                settings.CampaignUpdateMinutes,
                settings.StallTimeoutMinutes),
            _miner.Inventory
                .Where(c => !c.IsChannelBadge)
                .DistinctBy(c => c.Game.Name)
                .OrderBy(c => c.Game.Name, StringComparer.OrdinalIgnoreCase)
                .Select(c => DtoMapper.Category(c.Game.Name, c.ImageUrl))
                .ToList(),
            settings.BadgeChannels.Select(c => DtoMapper.BadgeChannel(c.Id, _miner)).ToList(),
            settings.PointsChannels.Select(c => DtoMapper.PointsChannel(c.Id, _miner)).ToList());
    });

    /// <returns>An error message, or null if the settings were saved.</returns>
    public Task<string?> UpdateSettingsAsync(SettingsDto update) => _thread.InvokeAsync(() =>
    {
        var settings = _miner.Settings;
        if (BadgeEntries(update.BadgeChannels, settings) is not { } badgeChannels
            || PointsChannelOptions(update.PointsChannels, settings) is not { } pointsChannels)
            return "A channel in the list is invalid. Reload the page.";
        var refresh = !badgeChannels.Select(c => c.Id).SequenceEqual(settings.BadgeChannels.Select(c => c.Id))
            || !pointsChannels.Select(c => c.Id).ToHashSet().SetEquals(settings.PointsChannels.Select(c => c.Id));
        var orderChanged = !pointsChannels.Select(OptionsKey).SequenceEqual(settings.PointsChannels.Select(OptionsKey));
        var badgeTicked = pointsChannels
            .Where(c => c.Badge && settings.PointsChannels.Any(old => old.Id == c.Id && !old.Badge))
            .Select(c => c.Id)
            .ToList();
        settings.BadgeChannels = badgeChannels;
        settings.PointsChannels = pointsChannels;
        settings.SearchIntervalMinutes = Math.Clamp(
            update.SearchIntervalMinutes, AppSettings.MinSearchInterval, AppSettings.MaxSearchInterval);
        var campaignUpdate = Math.Clamp(update.CampaignUpdateMinutes, AppSettings.MinCampaignUpdate, AppSettings.MaxCampaignUpdate);
        // Restarts the campaign update timer with the new interval.
        refresh |= campaignUpdate != settings.CampaignUpdateMinutes;
        settings.CampaignUpdateMinutes = campaignUpdate;
        settings.StallTimeoutMinutes = Math.Clamp(update.StallTimeoutMinutes, AppSettings.MinStallTimeout, AppSettings.MaxStallTimeout);
        settings.MineBadges = update.MineBadges;
        settings.MineEmotes = update.MineEmotes;
        settings.MineGameItems = update.MineGameItems;
        settings.AvailableDropsCheck = update.AvailableDropsCheck;
        settings.PriorityMode = update.PriorityMode;
        settings.Priority = Names(update.Priority).ToList();
        settings.Exclude = new SortedSet<string>(Names(update.Exclude), StringComparer.Ordinal);
        _inventoryRevision++;
        SaveSettings();
        if (refresh)
            _miner.RefreshInventory();
        else if (orderChanged)
            _miner.ApplyPointsOrder();
        else
            ScheduleApply();
        _miner.CheckLiveBadges(badgeTicked);
        return null;
    });

    private static PointsChannelOptionsDto PointsChannelOptionsDto(PointsChannelOptions c)
    {
        var entry = DtoMapper.ChannelEntry(c);
        return new(entry.Id, entry.Login, entry.Name, entry.AvatarUrl, c.Points, c.Streak, c.Badge);
    }

    /// <summary>A stored entry keeps what Twitch reported; a new one takes the details the page looked up.</summary>
    /// <returns>Null if the entry isn't a channel.</returns>
    private static ChannelEntry? Entry<T>(long id, string login, string? name, string? avatarUrl, List<T> stored) where T : ChannelEntry
    {
        if (stored.FirstOrDefault(c => c.Id == id) is { } known)
            return known;
        if (id <= 0 || ChannelLogin(login) != login)
            return null;
        return new ChannelEntry { Id = id, Login = login, Name = name, AvatarUrl = avatarUrl };
    }

    /// <returns>Null if an entry isn't a channel; null entries keep the current list.</returns>
    private static List<ChannelEntry>? BadgeEntries(IReadOnlyList<ChannelEntryDto>? entries, AppSettings settings)
    {
        if (entries is null)
            return settings.BadgeChannels;
        var result = new List<ChannelEntry>();
        foreach (var dto in entries)
        {
            if (Entry(dto.Id, dto.Login, dto.Name, dto.AvatarUrl, settings.BadgeChannels) is not { } entry)
                return null;
            if (result.All(c => c.Id != entry.Id))
                result.Add(entry);
        }
        return result;
    }

    /// <returns>Null if an entry isn't a channel; null entries keep the current options.</returns>
    private static List<PointsChannelOptions>? PointsChannelOptions(IReadOnlyList<PointsChannelOptionsDto>? entries, AppSettings settings)
    {
        if (entries is null)
            return settings.PointsChannels;
        var result = new List<PointsChannelOptions>();
        foreach (var dto in entries)
        {
            if (Entry(dto.Id, dto.Login, dto.Name, dto.AvatarUrl, settings.PointsChannels) is not { } entry)
                return null;
            if (result.Any(c => c.Id == entry.Id))
                continue;
            result.Add(new PointsChannelOptions
            {
                Id = entry.Id,
                Login = entry.Login,
                Name = entry.Name,
                AvatarUrl = entry.AvatarUrl,
                Points = dto.Points,
                Streak = dto.Streak,
                Badge = dto.Badge,
            });
        }
        return result;
    }

    private static (long, bool, bool, bool) OptionsKey(PointsChannelOptions c) => (c.Id, c.Points, c.Streak, c.Badge);

    /// <summary>Accepts a channel name or a link to the channel.</summary>
    public static string? ChannelLogin(string? input)
    {
        var text = input?.Trim() ?? "";
        if (Uri.TryCreate(text, UriKind.Absolute, out var uri) && uri.Host is "twitch.tv" or "www.twitch.tv" or "m.twitch.tv")
            text = uri.AbsolutePath.Trim('/').Split('/')[0];
        text = text.TrimStart('@').ToLowerInvariant();
        return LoginRegex().IsMatch(text) ? text : null;
    }

    [GeneratedRegex("^[a-z0-9_]{1,25}$")]
    private static partial Regex LoginRegex();

    private static IEnumerable<string> Names(IReadOnlyList<string>? names) =>
        (names ?? []).Select(n => n?.Trim() ?? "").Where(n => n.Length > 0).Distinct();

    private void ScheduleApply()
    {
        _applyTimer?.Cancel();
        var timer = new CancellationTokenSource();
        _applyTimer = timer;
        _ = ApplyAsync();

        async Task ApplyAsync()
        {
            await Task.Delay(ApplyDelay);
            if (!timer.IsCancellationRequested)
                _miner.ApplyGameSettings();
        }
    }

    /// <returns>An error message, or null if the login was accepted.</returns>
    public Task<string?> LogInAsync(string? redirectUrl) => _thread.InvokeAsync(() =>
    {
        if (!_miner.Login.IsLoginPending)
            return "No login is pending";
        if (!Uri.TryCreate(redirectUrl?.Trim(), UriKind.Absolute, out var redirect) || !redirect.OriginalString.Contains("access_token="))
            return "This address doesn't contain a Twitch login";
        return _miner.Login.CompleteLogin(redirect) ? null : "This address doesn't belong to the current login link";
    });

    public Task RefreshAsync() => _thread.InvokeAsync(_miner.RefreshInventory);

    public Task PauseAsync() => _thread.InvokeAsync(() =>
    {
        _miner.Pause();
        SaveSettings();
    });

    public Task ResumeAsync() => _thread.InvokeAsync(() =>
    {
        _miner.Resume();
        SaveSettings();
    });

    public Task<bool> PinAsync(string? id) => _thread.InvokeAsync(() =>
    {
        if (_miner.Settings.Paused || _miner.Inventory.FirstOrDefault(c => c.Id == id) is not { CanPin: true } campaign)
            return false;
        _miner.Pin(campaign);
        return true;
    });

    public Task<bool> SetIgnoredAsync(bool campaign, string id, bool ignored) => _thread.InvokeAsync(() =>
    {
        var settings = _miner.Settings;
        string name;
        if (campaign)
        {
            if (_miner.Inventory.FirstOrDefault(c => c.Id == id) is not { } found)
                return false;
            name = $"campaign {found.Name} ({found.Game.Name})";
        }
        else
        {
            if (_miner.Inventory.SelectMany(c => c.Drops).FirstOrDefault(d => d.Id == id) is not { } found)
                return false;
            name = $"drop {found.RewardsText()} ({found.Campaign.Name})";
        }
        var set = campaign ? settings.IgnoredCampaigns : settings.IgnoredDrops;
        if (!(ignored ? set.Add(id) : set.Remove(id)))
            return true;
        _miner.Print(ignored ? $"Ignoring {name}" : $"No longer ignoring {name}");
        _inventoryRevision++;
        SaveSettings();
        _miner.ApplyGameSettings();
        return true;
    });

    public Task UnpinAsync() => _thread.InvokeAsync(() =>
    {
        if (_miner.Settings.PinnedCampaign is not null)
            _miner.Pin(null);
    });

    /// <returns>The channel, or an error message.</returns>
    public async Task<(ChannelEntryDto? Channel, string? Error)> LookUpChannelAsync(string? input, CancellationToken ct)
    {
        if (ChannelLogin(input) is not { } login)
            return (null, "Enter a channel name or a link to the channel");
        try
        {
            if ((await _miner.LookUpLoginsAsync([login], ct)).FirstOrDefault() is not { } user)
                return (null, $"There is no Twitch channel named {login}");
            return (DtoMapper.ChannelEntry(await _thread.InvokeAsync(() => _miner.Entry(user))), null);
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException)
        {
            return (null, $"Twitch couldn't be reached: {ex.Message}");
        }
    }

    public async Task<(List<CategoryDto>? Categories, string? Error)> SearchCategoriesAsync(string? query, CancellationToken ct)
    {
        if (query?.Trim() is not { Length: >= 2 } trimmed)
            return ([], null);
        try
        {
            var found = await _miner.SearchCategoriesAsync(trimmed, ct);
            return (found.Select(c => DtoMapper.Category(c.Name, c.BoxArtUrl)).ToList(), null);
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException)
        {
            return (null, $"Twitch couldn't be reached: {ex.Message}");
        }
    }

    /// <returns>An error message, or null if the channel is on the list.</returns>
    public async Task<string?> AddPointsChannelAsync(long id, CancellationToken ct)
    {
        JsonObject? user;
        try
        {
            user = (await _miner.LookUpUsersAsync([id], ct)).FirstOrDefault();
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException)
        {
            return $"Twitch couldn't be reached: {ex.Message}";
        }
        if (user is null)
            return "Twitch doesn't know this channel";
        await _thread.InvokeAsync(() =>
        {
            var settings = _miner.Settings;
            if (settings.PointsChannels.Any(c => c.Id == id))
                return;
            var entry = _miner.Entry(user);
            settings.PointsChannels.Add(new PointsChannelOptions { Id = id, Login = entry.Login, Name = entry.Name, AvatarUrl = entry.AvatarUrl });
            _inventoryRevision++;
            SaveSettings();
            _miner.RefreshInventory();
        });
        return null;
    }

    public Task<bool> WatchAsync(long channelId) => _thread.InvokeAsync(() =>
    {
        if (_miner.Settings.Paused || _miner.ChannelList.FirstOrDefault(c => c.Id == channelId) is not { Online: true } channel)
            return false;
        _miner.SwitchTo(channel);
        return true;
    });

    public async IAsyncEnumerable<StatusDto> WatchStatusAsync([EnumeratorCancellation] CancellationToken cancellationToken)
    {
        while (!cancellationToken.IsCancellationRequested)
        {
            yield return await GetStatusAsync();
            await Task.Delay(TimeSpan.FromSeconds(1), cancellationToken).ConfigureAwait(ConfigureAwaitOptions.SuppressThrowing);
        }
    }
}
