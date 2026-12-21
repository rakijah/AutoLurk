using System.Diagnostics;
using System.Runtime.ExceptionServices;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using AutoLurk.Core.Models;
using AutoLurk.Core.Settings;
using AutoLurk.Core.Twitch;
using AutoLurk.Core.Util;
using AutoLurk.Core.Websockets;

namespace AutoLurk.Core.Mining;

public sealed class Miner(AppSettings settings, AccountPaths paths)
{
    private static readonly TimeSpan WatchInterval = TimeSpan.FromSeconds(20);
    private static readonly TimeSpan RewardPollInterval = TimeSpan.FromMinutes(10);
    private static readonly TimeSpan MaxDelayStep = TimeSpan.FromSeconds(30);
    private static readonly TimeSpan PointsRefreshInterval = TimeSpan.FromMinutes(2);
    private static readonly TimeSpan WebsocketConnectTimeout = TimeSpan.FromSeconds(10);
    private const int ChannelsPerGame = 8;
    private const int MaxRetryDelaySeconds = 300;
    private static readonly TimeSpan StallSkip = TimeSpan.FromMinutes(30);
    private static readonly TimeSpan ChannelsMaxAge = TimeSpan.FromMinutes(2);
    private static readonly string[] DropNotificationTypes =
        ["user_drop_reward_reminder_notification", "quests_viewer_reward_campaign_earned_emote"];

    private readonly AsyncManualResetEvent _stateChange = new();
    private readonly AsyncManualResetEvent _watchingRestart = new();
    private readonly AwaitableValue<Channel> _watching = new();
    private readonly Dictionary<long, Channel> _channels = [];
    private readonly List<Game> _wantedGames = [];
    private readonly Dictionary<string, TimedDrop> _drops = [];
    private readonly Queue<DateTimeOffset> _maintenanceTriggers = new();
    private List<DropsCampaign> _inventory = [];
    private MinerState _state = MinerState.Idle;
    private bool _gameSettingsChanged;
    private bool _refreshRequested;
    private readonly SessionStore _sessionStore = new(paths.Session);
    private DateTimeOffset _lastRewardPoll;
    private long _lastRewardPollChannel;
    private CancellationTokenSource? _runCts;
    private CancellationTokenSource? _maintenanceCts;
    private Exception? _fatal;
    private WebsocketPool? _pool;
    private TwitchClient? _twitch;
    private Channel? _selectedChannel;
    private string? _idleReason;
    private readonly HashSet<string> _badgeDropsInProgress = [];
    private readonly HashSet<long> _badgeChecks = [];
    private readonly DateTimeOffset _startedAt = DateTimeOffset.UtcNow;
    private readonly HashSet<string> _reportedClaims = [];
    private HashSet<long> _unknownBadgeChannels = [];
    private HashSet<long> _checkedBadgeChannels = [];
    private Channel? _second;
    private HashSet<long> _topicChannels = [];
    private HashSet<long> _raidChannels = [];
    private readonly Lock _topicLock = new();
    private DateTimeOffset _channelsFetchedAt;
    private readonly Dictionary<long, DateTimeOffset> _stalled = [];
    private (long ChannelId, int Minutes)? _elsewhere;
    private string? _progressDropId;
    private int _progressMinutes;
    private DateTimeOffset _progressAt;
    private bool _pausedOutside;
    private readonly OutsideWatching _outside = new();
    private string? _noCampaignsMessage;
    private DateTimeOffset _lastPointsRefresh;
    private WatchReason _primaryReason;
    private WatchReason _secondReason;
    private ChannelPoints? _points;

    public AppSettings Settings { get; } = settings;
    public ChannelPoints Points => _points ??= new ChannelPoints(this);
    public IReadOnlyList<OutsideWatch> OutsideWatching => _outside.Current;

    /// <summary>True while drops stall because a stream open outside AutoLurk takes the account's only drop slot.</summary>
    public bool DropPausedOutside => _pausedOutside && _outside.PointsCount > 0;
    public LoginInfo Login { get; } = new();
    public ProgressTracker Progress { get; } = new();
    public List<Channel> ChannelList { get; } = [];
    public List<Websocket> Websockets { get; } = [];
    public IReadOnlyList<DropsCampaign> Inventory => _inventory;
    public DateTimeOffset? LastUpdated { get; private set; }

    public string Status { get; private set; } = "Idle";

    public MinerActivity Activity { get; private set; } = MinerActivity.Default;

    public event EventHandler? InventoryChanged;
    public event EventHandler<string>? Output;
    public event EventHandler<TimedDrop>? DropClaimed;
    public event EventHandler<IReadOnlyCollection<string>>? GamesDiscovered;
    public event EventHandler<PointsEarned>? PointsEarned;
    public event EventHandler<Channel>? StreakKept;
    public event EventHandler? OutsideWatchingChanged;

    public event EventHandler<string>? OwnAvatarChanged;

    /// <summary>Raised when the stored channel lists change, or what Twitch reports about their channels.</summary>
    public event EventHandler? ChannelsChanged;

    /// <summary>IDs in <see cref="AppSettings.BadgeChannels"/> that Twitch doesn't know.</summary>
    public IReadOnlySet<long> UnknownBadgeChannels => _unknownBadgeChannels;

    private readonly Dictionary<string, string> _avatars = [];
    private readonly HashSet<string> _avatarLookups = [];
    private bool _ownAvatarFetched;
    private string? _ownAvatar;
    private static readonly Regex AvatarSize = new(@"-\d+x\d+\.", RegexOptions.Compiled);

    /// <summary>Profile image URLs by login.</summary>
    public IReadOnlyDictionary<string, string> Avatars => _avatars;

    internal void SetAvatar(string login, string? url)
    {
        // Sources return 50x50 or 150x150; the pages show at most 40px.
        if (!string.IsNullOrEmpty(url))
            _avatars[login] = AvatarSize.Replace(url, "-70x70.", 1);
    }

    internal void OnChannelsChanged() => ChannelsChanged?.Invoke(this, EventArgs.Empty);

    /// <summary>Applies what Twitch reports about a user to a stored channel.</summary>
    /// <returns>True if anything changed.</returns>
    internal bool UpdateEntry(ChannelEntry entry, JsonObject user)
    {
        var login = user.Str("login");
        SetAvatar(login, user.StrOrNull("profileImageURL"));
        return entry.Update(login, user.StrOrNull("displayName"), _avatars.GetValueOrDefault(login));
    }

    /// <summary>Copies what Twitch reports about a user into a new stored channel.</summary>
    public ChannelEntry Entry(JsonObject user)
    {
        var entry = new ChannelEntry { Id = user.Long("id") };
        UpdateEntry(entry, user);
        return entry;
    }

    public Task<List<JsonObject>> LookUpUsersAsync(IEnumerable<long> ids, CancellationToken ct) =>
        LookUpUsersAsync(ids.Select(id => id.ToString()), GqlQueries.UsersById, "ids", ct);

    public Task<List<JsonObject>> LookUpLoginsAsync(IEnumerable<string> logins, CancellationToken ct) =>
        LookUpUsersAsync(logins, GqlQueries.UsersByLogin, "logins", ct);

    private async Task<List<JsonObject>> LookUpUsersAsync(IEnumerable<string> keys, GqlOperation query, string variable, CancellationToken ct)
    {
        var users = new List<JsonObject>();
        foreach (var chunk in keys.Distinct().Chunk(100))
        {
            var operation = query.WithVariables(new JsonObject
            {
                [variable] = new JsonArray(chunk.Select(k => (JsonNode?)JsonValue.Create(k)).ToArray()),
            });
            for (var attempt = 1; ; attempt++)
            {
                var response = (await Twitch.AnonymousGqlAsync([operation], ct)).FirstOrDefault();
                if (response?["data"]?["users"] is JsonArray found)
                {
                    users.AddRange(found.Objects());
                    break;
                }
                if (attempt == 3)
                    throw new GqlException($"Channel lookup failed: {response?.ToJsonString()}");
                await Task.Delay(TimeSpan.FromSeconds(2 * attempt), ct);
            }
        }
        return users;
    }

    /// <summary>Twitch categories matching a search, named like campaigns name their game.</summary>
    public async Task<List<(string Name, string? BoxArtUrl)>> SearchCategoriesAsync(string query, CancellationToken ct)
    {
        var operation = GqlQueries.SearchCategories.WithVariables(new JsonObject { ["query"] = query });
        JsonArray? edges = null;
        // Twitch sometimes answers with empty data; a second try usually works.
        for (var attempt = 1; edges is null; attempt++)
        {
            var response = (await Twitch.AnonymousGqlAsync([operation], ct)).FirstOrDefault();
            edges = response?["data"]?["searchCategories"]?["edges"] as JsonArray;
            if (edges is null && attempt == 2)
                throw new GqlException($"Category search failed: {response?.ToJsonString()}");
        }
        return edges.Objects()
            .Select(e => e["node"])
            .OfType<JsonObject>()
            .Select(node => (new Game(node).Name, node.StrOrNull("boxArtURL")))
            .ToList();
    }

    /// <summary>Looks up the avatar of the logged-in account, retried at each inventory fetch until it worked once per run.</summary>
    private async Task FetchOwnAvatarAsync(CancellationToken ct)
    {
        if (_ownAvatarFetched || _twitch?.Auth.UserId is not (> 0 and var userId))
            return;
        try
        {
            var response = (await Twitch.AnonymousGqlAsync(
                [GqlQueries.UsersById.WithVariables(new JsonObject { ["ids"] = new JsonArray(userId.ToString()) })], ct)).FirstOrDefault();
            if (response?["data"]?["users"]?[0] is not { } user)
                return;
            _ownAvatarFetched = true;
            SetAvatar(user.Str("login"), user.StrOrNull("profileImageURL"));
            if (_avatars.GetValueOrDefault(user.Str("login")) is { } url && url != _ownAvatar)
            {
                _ownAvatar = url;
                OwnAvatarChanged?.Invoke(this, url);
            }
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException)
        {
            Log($"Account avatar lookup failed: {ex.Message}");
        }
    }

    /// <summary>Looks up the avatar of a channel none of the other sources covered, once per login.</summary>
    private async Task LookUpAvatarAsync(string login, CancellationToken ct)
    {
        if (_avatars.ContainsKey(login) || !_avatarLookups.Add(login))
            return;
        try
        {
            var response = (await Twitch.AnonymousGqlAsync(
                [GqlQueries.UsersByLogin.WithVariables(new JsonObject { ["logins"] = new JsonArray(login) })], ct)).FirstOrDefault();
            SetAvatar(login, response?["data"]?["users"]?[0].StrOrNull("profileImageURL"));
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException)
        {
            Log($"Avatar lookup failed: {ex.Message}");
        }
    }

    /// <summary>IDs in <see cref="AppSettings.BadgeChannels"/> that the last campaign update looked up.</summary>
    public IReadOnlySet<long> CheckedBadgeChannels => _checkedBadgeChannels;

    /// <summary>The watched channels with what each one is watched for; at most two.</summary>
    public IReadOnlyList<(Channel Channel, WatchReason Reason)> Watched =>
        _watching.Value is not { } primary ? []
        : _second is { } second ? [(primary, _primaryReason), (second, _secondReason)]
        : [(primary, _primaryReason)];

    internal TwitchClient Twitch => _twitch ?? throw new InvalidOperationException("Miner is not running");
    internal CancellationToken Token { get; private set; }
    internal Dictionary<string, DropsCampaign> Campaigns { get; } = [];

    public void Print(string message) => Output?.Invoke(this, message);

    internal void Log(string message) => Debug.WriteLine($"{DateTime.Now:HH:mm:ss.fff} {message}");

    internal void Run(Func<Task> work)
    {
        _ = Wrapper();

        async Task Wrapper()
        {
            try
            {
                await work();
            }
            catch (OperationCanceledException) when (Token.IsCancellationRequested)
            {
            }
            catch (Exception ex)
            {
                Log(ex.ToString());
                Print($"Error: {ex.Message}");
            }
        }
    }

    private void RunCritical(Func<Task> work)
    {
        _ = Wrapper();

        async Task Wrapper()
        {
            try
            {
                await work();
            }
            catch (OperationCanceledException) when (Token.IsCancellationRequested)
            {
            }
            catch (Exception ex)
            {
                _fatal ??= ex;
                _runCts?.Cancel();
            }
        }
    }

    public void ChangeState(MinerState state)
    {
        _state = state;
        _stateChange.Set();
    }

    public void ApplyGameSettings()
    {
        _gameSettingsChanged = true;
        _stateChange.Set();
    }

    public void RefreshInventory()
    {
        _refreshRequested = true;
        _stateChange.Set();
    }

    public DropsCampaign? Pinned =>
        Settings.PinnedCampaign is { } id ? Campaigns.GetValueOrDefault(id) : null;

    public event EventHandler? PinChanged;

    public void Pin(DropsCampaign? campaign)
    {
        Settings.PinnedCampaign = campaign?.Id;
        PinChanged?.Invoke(this, EventArgs.Empty);
        Print(campaign is null ? "Campaign unpinned" : $"Mining now: {campaign.Name} ({campaign.Game.Name})");
        ApplyGameSettings();
    }

    /// <summary>Stops all contact with Twitch, including the websockets, until <see cref="Resume"/>.</summary>
    public void Pause()
    {
        if (Settings.Paused)
            return;
        Settings.Paused = true;
        Print("Mining paused");
        StopWatching();
        if (_pool is { } pool)
            Run(() => pool.StopAsync(clearTopics: false));
        if (_state is not (MinerState.Restart or MinerState.Exit))
            ChangeState(MinerState.Idle);
    }

    public void Resume()
    {
        if (!Settings.Paused)
            return;
        Settings.Paused = false;
        Print("Mining resumed");
        RefreshInventory();
    }

    public void SwitchTo(Channel channel)
    {
        _selectedChannel = channel;
        ChangeState(MinerState.ChannelSwitch);
    }

    public void ApplyPointsOrder()
    {
        Points.Reorder();
        SyncChannelTopics();
        RequestSwitch();
    }

    private void RequestSwitch()
    {
        if (_state is not (MinerState.Restart or MinerState.Exit))
            ChangeState(MinerState.ChannelSwitch);
    }

    internal void OnStreakChanged() => RequestSwitch();

    internal void OnPointsEarned(PointsEarned earned) => PointsEarned?.Invoke(this, earned);

    internal void OnStreakKept(Channel channel) => StreakKept?.Invoke(this, channel);

    public Task RevokeLoginAsync() => _twitch is null ? Task.CompletedTask : _twitch.Auth.RevokeAsync(Token);

    public async Task RunAsync(CancellationToken appToken)
    {
        while (true)
        {
            var runCts = CancellationTokenSource.CreateLinkedTokenSource(appToken);
            _runCts = runCts;
            _fatal = null;
            try
            {
                await RunOnceAsync(runCts.Token);
                return;
            }
            catch (ReloadRequestedException)
            {
            }
            catch (OperationCanceledException) when (appToken.IsCancellationRequested)
            {
                return;
            }
            catch (OperationCanceledException) when (_fatal is not null)
            {
                ExceptionDispatchInfo.Capture(_fatal).Throw();
            }
            finally
            {
                await runCts.CancelAsync();
                await ShutdownAsync();
                runCts.Dispose();
                _runCts = null;
            }
        }
    }

    private async Task ShutdownAsync()
    {
        StopWatching();
        _maintenanceCts?.Cancel();
        _maintenanceCts = null;
        if (_pool is not null)
            await _pool.StopAsync(clearTopics: true);
        _pool = null;
        foreach (var channel in _channels.Values.Concat(Points.Channels.Select(p => p.Channel)))
            channel.Remove();
        _channels.Clear();
        ChannelList.Clear();
        _drops.Clear();
        Campaigns.Clear();
        _inventory = [];
        InventoryChanged?.Invoke(this, EventArgs.Empty);
        _wantedGames.Clear();
        _maintenanceTriggers.Clear();
        _twitch?.Dispose();
        _twitch = null;
    }

    private async Task RunOnceAsync(CancellationToken ct)
    {
        Token = ct;
        _state = MinerState.Idle;
        _refreshRequested = false;
        _ownAvatarFetched = false;
        _twitch = new TwitchClient(ClientTypes.AndroidApp, Login, _sessionStore, Print);
        _topicChannels = [];
        _raidChannels = [];
        _pool = new WebsocketPool(Websockets, _twitch.Auth, _twitch.Client, Run, ex => Log(ex.ToString()));
        _twitch.Auth.Expired += (_, _) => Run(() => Twitch.Auth.ValidateAsync(Token));
        var backoff = new ExponentialBackoff(MaxRetryDelaySeconds, @base: 3);
        while (true)
        {
            try
            {
                await _twitch.Auth.ValidateAsync(ct);
                break;
            }
            catch (Exception ex) when (!ct.IsCancellationRequested)
            {
                await WaitForRetryAsync(ex, backoff.Next(), ct);
            }
        }
        backoff.Reset();
        if (!Settings.Paused)
            await _pool.StartAsync(ct);
        RunCritical(WatchLoopAsync);
        Run(() => SingleChannelLoopAsync(ct));
        var userId = _twitch.Auth.UserId;
        _pool.AddTopics(
        [
            new WebsocketTopic(TopicNames.UserDrops, userId, ProcessDropsAsync),
            new WebsocketTopic(TopicNames.UserNotifications, userId, ProcessNotificationsAsync),
            new WebsocketTopic(TopicNames.UserPoints, userId, ProcessPointsAsync),
        ]);
        var fullCleanup = false;
        ChangeState(MinerState.InventoryFetch);
        while (true)
        {
            ct.ThrowIfCancellationRequested();
            if (_refreshRequested && _state is not (MinerState.Restart or MinerState.Exit))
                _state = MinerState.InventoryFetch;
            if (_gameSettingsChanged && _state is not (MinerState.InventoryFetch or MinerState.Restart or MinerState.Exit))
                _state = MinerState.GamesUpdate;
            // Requested refreshes stay pending until Resume.
            if (Settings.Paused && _state is not (MinerState.Restart or MinerState.Exit))
                _state = MinerState.Idle;
            var state = _state;
            try
            {
                switch (_state)
                {
                    case MinerState.Idle:
                        Activity = MinerActivity.Idle;
                        Status = Settings.Paused ? "Paused" : _idleReason ?? "Idle";
                        _idleReason = null;
                        StopWatching();
                        _stateChange.Reset();
                        break;

                    case MinerState.InventoryFetch:
                        _refreshRequested = false;
                        Activity = MinerActivity.Maintenance;
                        await ConnectWebsocketsAsync(ct);
                        await FetchInventoryAsync(ct);
                        await FetchOwnAvatarAsync(ct);
                        GamesDiscovered?.Invoke(this, _inventory.Where(c => !c.IsChannelBadge).Select(c => c.Game.Name).ToHashSet());
                        ChangeState(MinerState.GamesUpdate);
                        break;

                    case MinerState.GamesUpdate:
                        _gameSettingsChanged = false;
                        foreach (var campaign in _inventory.Where(c => !c.Upcoming).ToList())
                        {
                            foreach (var drop in campaign.Drops.Where(d => d.CanClaim).ToList())
                                await drop.ClaimAsync(ct);
                        }
                        UpdateWantedGames();
                        fullCleanup = true;
                        RestartWatching();
                        ChangeState(MinerState.ChannelsCleanup);
                        break;

                    case MinerState.ChannelsCleanup:
                        Status = "Cleaning up channels...";
                        CleanupChannels(fullCleanup);
                        fullCleanup = false;
                        if (_wantedGames.Count > 0)
                        {
                            _noCampaignsMessage = null;
                            ChangeState(MinerState.ChannelsFetch);
                        }
                        else
                        {
                            var priorityOnly = Settings.PriorityMode == PriorityMode.PriorityOnly;
                            (_idleReason, var message) = priorityOnly && Settings.Priority.Count == 0
                                ? ("The priority list is empty", "The priority list is empty. Add games to it or choose to mine all games in Settings.")
                                : priorityOnly
                                    ? ("No active campaigns for the games in the priority list",
                                        "No active campaigns for the games in the priority list. To mine other games too, choose to mine all games in Settings.")
                                    : ("No active campaigns to mine", "No active campaigns to mine drops for. Waiting for an active campaign...");
                            if (message != _noCampaignsMessage)
                                Print(message);
                            _noCampaignsMessage = message;
                            ChangeState(Points.Channels.Count > 0 ? MinerState.ChannelSwitch : MinerState.Idle);
                        }
                        break;

                    case MinerState.ChannelsFetch:
                        Status = "Gathering channels...";
                        await FetchChannelsAsync(ct);
                        ChangeState(MinerState.ChannelSwitch);
                        break;

                    case MinerState.ChannelSwitch:
                        Status = "Switching the channel...";
                        SwitchChannel();
                        break;

                    case MinerState.Restart:
                        throw new ReloadRequestedException();

                    case MinerState.Exit:
                        Activity = MinerActivity.Default;
                        Status = "Exiting...";
                        return;
                }
                backoff.Reset();
            }
            catch (Exception ex) when (ex is not ReloadRequestedException && !ct.IsCancellationRequested)
            {
                await WaitForRetryAsync(ex, backoff.Next(), ct);
                if (_state is not (MinerState.Restart or MinerState.Exit))
                    _state = state;
                continue;
            }
            if ((_state == MinerState.Idle || _watching.Value is not null)
                && _wantedGames.Count > 0 && !Settings.Paused)
            {
                if (!await _stateChange.WaitAsync(Settings.SearchInterval, ct))
                    ChangeState(MinerState.ChannelsFetch);
            }
            else
            {
                await _stateChange.WaitAsync(ct);
            }
        }
    }

    private async Task ConnectWebsocketsAsync(CancellationToken ct)
    {
        if (Settings.Paused)
            return;
        try
        {
            await _pool!.StartAsync(ct).WaitAsync(WebsocketConnectTimeout, ct);
        }
        catch (TimeoutException)
        {
            Log("Websockets are not connected, continuing without them");
        }
    }

    private async Task WaitForRetryAsync(Exception error, TimeSpan delay, CancellationToken ct)
    {
        Log(error.ToString());
        var seconds = Math.Max(1, (int)Math.Round(delay.TotalSeconds));
        Print($"Update failed, retrying in {seconds} seconds: {error.Message}");
        Status = "Update failed, retrying...";
        Activity = _watching.Value is null ? MinerActivity.Idle : MinerActivity.Active;
        var deadline = DateTimeOffset.UtcNow.AddSeconds(seconds);
        while (DateTimeOffset.UtcNow < deadline
            && !_refreshRequested
            && _state is not (MinerState.Restart or MinerState.Exit))
            await Task.Delay(TimeSpan.FromSeconds(1), ct);
    }

    private void UpdateWantedGames()
    {
        _wantedGames.Clear();
        var priority = Settings.Priority;
        var priorityOnly = Settings.PriorityMode == PriorityMode.PriorityOnly;
        IEnumerable<DropsCampaign> sorted = _inventory;
        if (Settings.PriorityMode == PriorityMode.EndingSoonest)
            sorted = sorted.OrderBy(c => c.EndsAt);
        else if (Settings.PriorityMode == PriorityMode.LowAvailabilityFirst)
            sorted = sorted.OrderBy(c => c.Availability);
        sorted = sorted.OrderBy(c => priority.IndexOf(c.Game.Name) is var index and >= 0 ? index : int.MaxValue);
        sorted = sorted.OrderByDescending(c => c.IsChannelBadge);
        _inventory = sorted.ToList();
        foreach (var campaign in _inventory)
        {
            var game = campaign.Game;
            if (!_wantedGames.Contains(game)
                && !Settings.Exclude.Contains(game.Name)
                && (!priorityOnly || priority.Contains(game.Name) || campaign.IsReward)
                && campaign.CanFinish)
            {
                _wantedGames.Add(game);
            }
        }
        if (Settings.PinnedCampaign is null)
            return;
        if (Pinned is { } pinned && pinned.CanFinish)
        {
            _wantedGames.Remove(pinned.Game);
            _wantedGames.Insert(0, pinned.Game);
            return;
        }
        Print(Pinned is { } ended
            ? $"Pinned campaign {ended.Name} can't be mined any more, unpinning it"
            : "Pinned campaign is no longer available, unpinning it");
        Settings.PinnedCampaign = null;
        PinChanged?.Invoke(this, EventArgs.Empty);
    }

    private void CleanupChannels(bool fullCleanup)
    {
        var toRemove = _wantedGames.Count == 0 || fullCleanup
            ? _channels.Values.ToList()
            : _channels.Values
                .Where(c => !c.AclBased && (c.Offline || c.Game is null || !_wantedGames.Contains(c.Game)))
                .ToList();
        foreach (var channel in toRemove)
        {
            _channels.Remove(channel.Id);
            ChannelList.Remove(channel);
            channel.Remove();
        }
    }

    private IEnumerable<WebsocketTopic> ChannelTopics(long id) =>
    [
        new WebsocketTopic(TopicNames.ChannelStreamState, id, ProcessStreamStateAsync),
        new WebsocketTopic(TopicNames.ChannelStreamUpdate, id, ProcessStreamUpdateAsync),
    ];

    /// <summary>Subscribes to the stream topics of the watched and listed channels only.</summary>
    private void SyncChannelTopics()
    {
        if (_pool is null)
            return;
        lock (_topicLock)
            SyncChannelTopicsLocked(_pool);
    }

    private void SyncChannelTopicsLocked(WebsocketPool pool)
    {
        var wanted = Points.Channels.Select(p => p.Channel.Id)
            .Concat(Watched.Select(w => w.Channel.Id))
            .ToHashSet();
        var removed = _topicChannels.Except(wanted).ToList();
        var added = wanted.Except(_topicChannels).ToList();
        if (removed.Count > 0)
            pool.RemoveTopics(removed.SelectMany(ChannelTopicIds));
        if (added.Count > 0)
            pool.AddTopics(added.SelectMany(ChannelTopics));
        _topicChannels = wanted;

        // Raids only happen at the end of a live stream.
        var raids = Points.Channels
            .Where(p => p.Channel.Online && Settings.PointsOptions(p.Channel.Id).Points)
            .Select(p => p.Channel.Id)
            .ToHashSet();
        var raidsRemoved = _raidChannels.Except(raids).ToList();
        var raidsAdded = raids.Except(_raidChannels).ToList();
        if (raidsRemoved.Count > 0)
            pool.RemoveTopics(raidsRemoved.Select(id => WebsocketTopic.Format(TopicNames.ChannelRaid, id)));
        if (raidsAdded.Count > 0)
            pool.AddTopics(raidsAdded.Select(id => new WebsocketTopic(TopicNames.ChannelRaid, id, ProcessRaidAsync)));
        _raidChannels = raids;
    }

    private static IEnumerable<string> ChannelTopicIds(long id) =>
    [
        WebsocketTopic.Format(TopicNames.ChannelStreamState, id),
        WebsocketTopic.Format(TopicNames.ChannelStreamUpdate, id),
    ];

    private void RequestRegather()
    {
        if (_state is not (MinerState.Restart or MinerState.Exit))
            ChangeState(_wantedGames.Count > 0 ? MinerState.ChannelsFetch : MinerState.ChannelSwitch);
    }

    private async Task LoadPointsChannelsAsync(CancellationToken ct)
    {
        try
        {
            await Points.LoadAsync(ct);
        }
        catch (Exception ex) when (ex is not OperationCanceledException || !ct.IsCancellationRequested)
        {
            Log(ex.ToString());
            Print($"Channel points unavailable: {ex.Message}");
            return;
        }
        SyncChannelTopics();
    }

    private async Task FetchChannelsAsync(CancellationToken ct)
    {
        // While a drop is mined, only games that would be mined before it are searched.
        var current = DropWatching is { } watched && CanWatch(watched) ? watched : null;
        var currentRank = current is null ? int.MaxValue : GetPriority(current);
        var newChannels = current is null ? new HashSet<Channel>() : [current];
        var noAcl = new HashSet<Game>();
        var aclChannels = new HashSet<Channel>();
        foreach (var campaign in _inventory)
        {
            if (!_wantedGames.Contains(campaign.Game) || !campaign.CanFinish)
                continue;
            if ((campaign.IsPinned ? -1 : _wantedGames.IndexOf(campaign.Game)) > currentRank)
                continue;
            if (campaign.AllowedChannels.Count > 0)
                aclChannels.UnionWith(campaign.AllowedChannels);
            else
                noAcl.Add(campaign.Game);
        }
        aclChannels.ExceptWith(newChannels);
        await BulkCheckOnlineAsync(aclChannels, ct);
        newChannels.UnionWith(aclChannels);
        MinerException? failure = null;
        foreach (var game in noAcl)
        {
            try
            {
                newChannels.UnionWith(await GetLiveStreamsAsync(game, ct, dropsOnly: !IsRewardGame(game)));
            }
            catch (MinerException ex)
            {
                Log($"Channels unavailable: {ex}");
                failure = ex;
            }
        }
        if (failure is not null && !newChannels.Any(c => c.Online))
            throw failure;
        _channels.Clear();
        ChannelList.Clear();

        var watchingId = current?.Id;
        var ordered = newChannels
            .Where(c => c.Online || c.Id == watchingId)
            .GroupBy(c => c.Game)
            .SelectMany(group => group
                .OrderByDescending(c => c.Id == watchingId)
                .ThenByDescending(c => c.AclBased)
                .ThenByDescending(c => c.Viewers ?? -1)
                .Take(ChannelsPerGame))
            .OrderByDescending(c => c.Viewers ?? -1)
            .OrderByDescending(c => c.AclBased)
            .OrderBy(GetPriority)
            .ToList();
        foreach (var channel in newChannels.Except(ordered))
            channel.Remove();
        foreach (var channel in ordered)
        {
            _channels[channel.Id] = channel;
            ChannelList.Add(channel);
        }
        _channelsFetchedAt = DateTimeOffset.UtcNow;
        if (DropWatching is not null && current is null)
            StopWatching();
        foreach (var channel in _channels.Values)
        {
            if (!CanWatch(channel))
                continue;
            GetActiveCampaign(channel)?.FirstDrop?.Display(countdown: false);
            break;
        }
    }

    private void SwitchChannel()
    {
        var selected = _selectedChannel;
        _selectedChannel = null;
        if (Settings.Paused)
        {
            ChangeState(MinerState.Idle);
            return;
        }
        // A channel watched outside AutoLurk takes one of Twitch's two watch slots.
        var slots = _outside.PointsCount > 0 ? 1 : 2;
        var streaks = Points.StreakCandidates().Select(p => p.Channel).Where(c => !_outside.IsWatched(c.Id)).ToList();
        var pointsChannels = Points.PointsCandidates().Select(p => p.Channel).Where(c => !_outside.IsWatched(c.Id)).ToList();
        if (streaks.Count > 0 && selected is null)
        {
            var second = slots < 2 ? (null, WatchReason.None)
                : streaks.Count > 1
                    ? (streaks[1], WatchReason.Streak)
                    : (pointsChannels.FirstOrDefault(c => !c.Equals(streaks[0])), WatchReason.Points);
            Watch(streaks[0], WatchReason.Streak, second.Item1, second.Item1 is null ? WatchReason.None : second.Item2);
            _stateChange.Reset();
            return;
        }
        Channel? drop;
        if (selected is not null && _channels.GetValueOrDefault(selected.Id) is { } tracked && CanWatch(tracked))
            drop = tracked;
        else
            drop = _channels.Values.OrderBy(GetPriority).FirstOrDefault(ShouldSwitch)
                ?? (DropWatching is { } current && CanWatch(current) ? current : null);
        if (drop is not null && selected is null && !drop.Equals(DropWatching) && _wantedGames.Count > 0
            && DateTimeOffset.UtcNow - _channelsFetchedAt > ChannelsMaxAge)
        {
            // Channels other than the watched ones aren't tracked live, so look again before switching.
            ChangeState(MinerState.ChannelsFetch);
            return;
        }
        if (drop is not null)
        {
            Watch(drop, WatchReason.Drop, null, WatchReason.None);
            _stateChange.Reset();
            return;
        }
        var points = pointsChannels.Take(slots).ToList();
        if (points.Count > 0)
        {
            Watch(points[0], WatchReason.Points, points.ElementAtOrDefault(1), points.Count > 1 ? WatchReason.Points : WatchReason.None);
            _stateChange.Reset();
            return;
        }
        if (_watching.Value is not null)
            Print("No available channels to watch. Waiting for an ONLINE channel...");
        _idleReason ??= "No live channel to watch";
        ChangeState(MinerState.Idle);
    }

    private int GetPriority(Channel channel)
    {
        if (Pinned is { } pinned && pinned.CanEarn(channel))
            return -1;
        var byGame = channel.Game is { } game && _wantedGames.IndexOf(game) is var index and >= 0 ? index : int.MaxValue;
        return _inventory
            .Where(c => c.IsChannelBadge && c.CanEarn(channel))
            .Select(c => _wantedGames.IndexOf(c.Game))
            .Where(i => i >= 0)
            .Append(byGame)
            .Min();
    }

    private bool CanWatch(Channel channel)
    {
        if (Settings.Paused || !channel.Online)
            return false;
        if (_stalled.TryGetValue(channel.Id, out var until) && until > DateTimeOffset.UtcNow)
            return false;
        return _inventory.Any(campaign =>
            campaign.CanEarn(channel)
            && ((channel.Game is not null && (channel.DropsEnabled || campaign.IsReward) && _wantedGames.Contains(channel.Game))
                || campaign.Game.IsSpecial
                || (campaign.IsChannelBadge && _wantedGames.Contains(campaign.Game))));
    }

    private bool ShouldSwitch(Channel channel)
    {
        if (!CanWatch(channel))
            return false;
        var watching = DropWatching;
        if (watching is null || !CanWatch(watching))
            return true;
        var channelOrder = GetPriority(channel);
        var watchingOrder = GetPriority(watching);
        return channelOrder < watchingOrder
            || (channelOrder == watchingOrder && channel.AclBased && !watching.AclBased);
    }

    private Channel? DropWatching => _primaryReason == WatchReason.Drop ? _watching.Value : null;

    private void Watch(Channel channel, WatchReason reason, Channel? second, WatchReason secondReason, bool updateStatus = true)
    {
        Activity = MinerActivity.Active;
        _idleReason = null;
        var previous = _watching.Value;
        var previousSecond = _second;
        if (previous is not null)
            previous.IsWatching = false;
        if (previousSecond is not null)
            previousSecond.IsWatching = false;
        foreach (var listed in ChannelList)
            listed.IsWatching = listed.Equals(channel) || listed.Equals(second);
        channel.IsWatching = true;
        if (second is not null)
            second.IsWatching = true;
        var changed = !channel.Equals(previous) || reason != _primaryReason
            || !Equals(second, previousSecond) || secondReason != _secondReason;
        _primaryReason = reason;
        _second = second;
        _secondReason = secondReason;
        _watching.Set(channel);
        if (!channel.Equals(previous) || reason != WatchReason.Drop)
        {
            _progressDropId = null;
            _progressAt = DateTimeOffset.UtcNow;
            _elsewhere = null;
        }
        if (reason != WatchReason.Drop)
            SetOutsideDrop(null);
        SyncChannelTopics();
        if (!channel.Equals(previous))
        {
            if (GetActiveCampaign(channel)?.FirstDrop is { } drop)
                drop.Display(countdown: false);
            else
                Progress.Display(null);
        }
        var text = "Watching: " + string.Join(", ", Watched.Select(w => w.Channel.Name + ReasonText(w.Reason)));
        if (updateStatus && changed)
            Print(text);
        Status = Watched.Any(w => w.Reason == WatchReason.Drop) ? "Mining drops"
            : Watched.Any(w => w.Reason == WatchReason.Streak) ? "Keeping a watch streak"
            : "Earning channel points";
    }

    private static string ReasonText(WatchReason reason) => reason switch
    {
        WatchReason.Streak => " (watch streak)",
        WatchReason.Points => " (channel points)",
        _ => "",
    };

    private void StopWatching()
    {
        Progress.Display(null);
        _watching.Clear();
        _second = null;
        _primaryReason = _secondReason = WatchReason.None;
        foreach (var channel in ChannelList)
            channel.IsWatching = false;
        foreach (var points in Points.Channels)
            points.Channel.IsWatching = false;
        SetOutsideDrop(null);
        SyncChannelTopics();
    }

    private void RestartWatching()
    {
        Progress.StopTimer();
        _watchingRestart.Set();
    }

    internal void DisplayDrop(TimedDrop drop, bool countdown)
    {
        if (!Settings.Paused)
            Progress.Display(drop, countdown);
    }

    internal void OnDropClaimed(TimedDrop drop)
    {
        if (!_reportedClaims.Add(drop.Id))
            return;
        var campaign = drop.Campaign;
        Print($"Claimed drop: {campaign.Game.Name} {drop.RewardsText()} ({campaign.ClaimedDrops}/{campaign.TotalDrops})");
        DropClaimed?.Invoke(this, drop);
    }

    private async Task WatchLoopAsync()
    {
        var ct = Token;
        while (true)
        {
            var channel = await _watching.GetAsync(ct);
            if (!channel.Online)
            {
                var wasDrop = _primaryReason == WatchReason.Drop;
                StopWatching();
                if (wasDrop)
                    RequestRegather();
                else
                    RequestSwitch();
                continue;
            }
            var reason = _primaryReason;
            var elapsed = Stopwatch.StartNew();
            var streakEnded = false;
            foreach (var target in _second is { Online: true } second ? [channel, second] : new[] { channel })
            {
                _outside.MinerWatched(target.Id);
                try
                {
                    if (await target.SendWatchAsync(ct))
                        streakEnded |= Points.AddWatched(target.Id, WatchInterval);
                    else
                        Log($"Watch request failed for channel: {target.Name}");
                }
                catch (Exception ex) when (!ct.IsCancellationRequested)
                {
                    Log($"Watch request failed for channel: {target.Name}\n{ex}");
                }
            }
            if (_outside.Expire() is { Count: > 0 } expired)
            {
                foreach (var watch in expired)
                    Print($"{watch.Name} is no longer watched outside AutoLurk");
                OutsideWatchingChanged?.Invoke(this, EventArgs.Empty);
                streakEnded = true;
            }
            if (streakEnded)
                RequestSwitch();
            if (Watched.Any(w => w.Reason is WatchReason.Streak or WatchReason.Points)
                && DateTimeOffset.UtcNow - _lastPointsRefresh >= PointsRefreshInterval)
            {
                _lastPointsRefresh = DateTimeOffset.UtcNow;
                try
                {
                    await Points.RefreshAsync(ct);
                }
                catch (Exception ex) when (!ct.IsCancellationRequested)
                {
                    Log($"Channel points refresh failed: {ex}");
                }
            }
            try
            {
                if (reason == WatchReason.Drop
                    && _inventory.Any(c => c.IsReward)
                    && (channel.Id != _lastRewardPollChannel || DateTimeOffset.UtcNow - _lastRewardPoll >= RewardPollInterval)
                    && await PollRewardProgressAsync(channel, ct))
                    ChangeState(MinerState.GamesUpdate);
            }
            catch (Exception ex) when (!ct.IsCancellationRequested)
            {
                Log($"Reward progress check failed for channel: {channel.Name}\n{ex}");
            }
            await Task.Delay(Remaining(TimeSpan.FromSeconds(15), elapsed), ct);
            try
            {
                if (Progress.MinuteAlmostDone)
                    await EstimateProgressAsync(channel, ct);
            }
            catch (Exception ex) when (!ct.IsCancellationRequested)
            {
                Log($"Progress check failed: {ex}");
            }
            var stalled = reason == WatchReason.Drop && ReferenceEquals(DropWatching, channel) && IsStalled(channel);
            if (stalled && _outside.PointsCount > 0)
            {
                if (!_pausedOutside)
                    Print($"No drop progress on {channel.Name} while a stream is open outside AutoLurk. Close it to continue.");
                _pausedOutside = true;
            }
            else if (stalled)
            {
                _pausedOutside = false;
                Print($"No drop progress on {channel.Name} for {Settings.StallTimeout.TotalMinutes:0} minutes, looking for another channel");
                _stalled[channel.Id] = DateTimeOffset.UtcNow + StallSkip;
                StopWatching();
                RequestRegather();
                continue;
            }
            await WatchSleepAsync(Remaining(WatchInterval, elapsed), ct);
        }
    }

    private static TimeSpan Remaining(TimeSpan total, Stopwatch elapsed) =>
        total > elapsed.Elapsed ? total - elapsed.Elapsed : TimeSpan.Zero;

    private async Task WatchSleepAsync(TimeSpan delay, CancellationToken ct)
    {
        _watchingRestart.Reset();
        await _watchingRestart.WaitAsync(delay, ct);
    }

    private async Task EstimateProgressAsync(Channel channel, CancellationToken ct)
    {
        JsonNode? dropData = null;
        try
        {
            var context = await Twitch.GqlAsync(
                GqlQueries.DropSession.WithVariables(new JsonObject { ["channelID"] = channel.Id.ToString() }), ct);
            dropData = context["data"]?["currentUser"]?["dropCurrentSession"];
        }
        catch (GqlException)
        {
        }
        if (ReferenceEquals(DropWatching, channel))
            await CheckDropChannelAsync(channel, dropData as JsonObject, ct);
        if (dropData is JsonObject
            && _drops.GetValueOrDefault(dropData.Str("dropID")) is { } gqlDrop
            && gqlDrop.CanEarn(channel))
        {
            gqlDrop.UpdateMinutes(dropData.Int("currentMinutesWatched"));
            NoteProgress(gqlDrop);
            Log($"Drop progress from GQL: {gqlDrop.Name} ({gqlDrop.Campaign.Game}, {gqlDrop.CurrentMinutes}/{gqlDrop.RequiredMinutes})");
            return;
        }
        if (GetActiveCampaign(channel) is { } active)
        {
            active.BumpMinutes(channel);
            Log($"Drop progress from active search: {active.FirstDrop?.ToString() ?? active.Game.Name}");
        }
        else
        {
            Log("No active drop could be determined");
        }
    }

    private void NoteProgress(TimedDrop drop)
    {
        if (drop.Id == _progressDropId && drop.CurrentMinutes <= _progressMinutes)
            return;
        _progressDropId = drop.Id;
        _progressMinutes = drop.CurrentMinutes;
        _progressAt = DateTimeOffset.UtcNow;
        _pausedOutside = false;
    }

    private bool IsStalled(Channel channel) =>
        DateTimeOffset.UtcNow - _progressAt >= Settings.StallTimeout
        && GetActiveCampaign(channel) is { IsReward: false, FirstDrop: not null };

    /// <summary>
    /// The drop session keeps naming the last credited channel for a while after a switch,
    /// so another channel only counts once its minutes go up.
    /// </summary>
    private async Task CheckDropChannelAsync(Channel watching, JsonObject? session, CancellationToken ct)
    {
        var credited = session?["channel"] as JsonObject;
        var id = credited?.Long("id") ?? 0;
        var minutes = session.Int("currentMinutesWatched");
        var previous = _elsewhere;
        _elsewhere = id == 0 || id == watching.Id ? null : (id, minutes);
        if (_elsewhere is null)
        {
            SetOutsideDrop(null);
            return;
        }
        if (previous is not { } before || before.ChannelId != id || minutes <= before.Minutes)
            return;
        var watch = new OutsideWatch(id, credited.Str("name"), credited.Str("displayName"), OutsideKind.Drop);
        await LookUpAvatarAsync(watch.Login, ct);
        if (SetOutsideDrop(watch))
            Print($"Drop progress is counted on {watch.Name} instead of {watching.Name}. Is {watch.Name} open somewhere else?");
    }

    private bool SetOutsideDrop(OutsideWatch? watch)
    {
        if (!_outside.SetDrop(watch))
            return false;
        OutsideWatchingChanged?.Invoke(this, EventArgs.Empty);
        return true;
    }

    internal bool IsWatchedOutside(long channelId) => _outside.IsWatched(channelId);

    internal async Task OnOutsidePointsAsync(long channelId, Channel? known)
    {
        if (_outside.MinerWatchedRecently(channelId))
            return;
        var login = known?.Login;
        var name = known?.Name;
        if (login is null)
        {
            try
            {
                var response = (await Twitch.AnonymousGqlAsync(
                    [GqlQueries.UsersById.WithVariables(new JsonObject { ["ids"] = new JsonArray(channelId.ToString()) })],
                    Token)).FirstOrDefault();
                var user = response?["data"]?["users"]?[0];
                login = user.Str("login");
                name = user.Str("displayName");
                SetAvatar(login, user.StrOrNull("profileImageURL"));
            }
            catch (Exception ex) when (ex is GqlException or HttpRequestException)
            {
                Log($"Channel lookup failed: {ex.Message}");
            }
        }
        login = string.IsNullOrEmpty(login) ? channelId.ToString() : login;
        name = string.IsNullOrEmpty(name) ? login : name;
        if (!_outside.IsWatched(channelId) && login != channelId.ToString())
            await LookUpAvatarAsync(login, Token);
        if (!_outside.AddPoints(new OutsideWatch(channelId, login, name, OutsideKind.Points)))
            return;
        Print($"{name} is being watched outside AutoLurk");
        OutsideWatchingChanged?.Invoke(this, EventArgs.Empty);
        RequestSwitch();
    }

    private async Task SingleChannelLoopAsync(CancellationToken ct)
    {
        while (true)
        {
            await DelayUntilAsync(DateTimeOffset.UtcNow + Settings.SearchInterval, ct);
            if (Settings.Paused)
                continue;
            await PollSingleChannelsAsync(ct);
            try
            {
                if (await Points.PollAsync(ct))
                {
                    SyncChannelTopics();
                    RequestSwitch();
                }
            }
            catch (Exception ex) when (ex is MinerException or HttpRequestException
                || (ex is OperationCanceledException && !ct.IsCancellationRequested))
            {
                Log($"Channel points status check failed: {ex.Message}");
            }
        }
    }

    private async Task PollSingleChannelsAsync(CancellationToken ct)
    {
        var groups = _inventory
            .Where(c => c.AllowedChannels.Count == 1 && c.Active && !c.Finished)
            .Select(c => c.AllowedChannels[0])
            .GroupBy(c => c.Id)
            .ToList();
        if (groups.Count == 0)
            return;
        var users = new Dictionary<long, JsonNode>();
        try
        {
            var responses = await Task.WhenAll(
                groups.Select(g => g.First().StreamGql).Chunk(20).Select(chunk => Twitch.AnonymousGqlAsync(chunk, ct)));
            foreach (var response in responses.SelectMany(r => r))
            {
                if (response["data"]?["user"] is JsonObject user)
                    users[user.Long("id")] = user;
            }
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException
            || (ex is OperationCanceledException && !ct.IsCancellationRequested))
        {
            Log($"Channel status check failed: {ex.Message}");
            return;
        }
        foreach (var group in groups)
        {
            foreach (var channel in group)
                channel.ApplyStatus(users.GetValueOrDefault(group.Key));
        }
    }

    // Task.Delay doesn't count time the PC spends asleep.
    private static async Task DelayUntilAsync(DateTimeOffset deadline, CancellationToken ct)
    {
        while (deadline - DateTimeOffset.UtcNow is var remaining && remaining > TimeSpan.Zero)
            await Task.Delay(remaining < MaxDelayStep ? remaining : MaxDelayStep, ct);
    }

    private async Task MaintenanceAsync(CancellationToken ct)
    {
        var nextPeriod = DateTimeOffset.UtcNow + Settings.CampaignUpdateInterval;
        while (true)
        {
            var now = DateTimeOffset.UtcNow;
            if (now >= nextPeriod)
                break;
            var nextTrigger = nextPeriod;
            while (_maintenanceTriggers.Count > 0 && _maintenanceTriggers.Peek() <= nextTrigger)
                nextTrigger = _maintenanceTriggers.Dequeue();
            Log($"Maintenance task waiting until: {nextTrigger.ToLocalTime():T}");
            await DelayUntilAsync(nextTrigger, ct);
            if (DateTimeOffset.UtcNow >= nextPeriod)
                break;
            // A campaign started or ended, so the games to mine may have changed.
            if (nextTrigger != nextPeriod)
                ChangeState(MinerState.GamesUpdate);
        }
        ChangeState(MinerState.InventoryFetch);
    }

    private DropsCampaign? GetActiveCampaign(Channel? channel = null)
    {
        if (_wantedGames.Count == 0)
            return null;
        var watching = _watching.Value ?? channel;
        if (watching is null)
            return null;
        return _inventory.Where(c => c.CanEarn(watching))
            .OrderByDescending(c => c.IsPinned)
            .ThenBy(c => c.RemainingMinutes)
            .FirstOrDefault();
    }

    private IEnumerable<Channel> TrackedChannels(long channelId)
    {
        if (_channels.TryGetValue(channelId, out var channel))
            yield return channel;
        if (Points.Get(channelId) is { } points)
            yield return points.Channel;
    }

    private Task ProcessStreamStateAsync(long channelId, JsonObject message)
    {
        foreach (var channel in TrackedChannels(channelId))
        {
            switch (message.Str("type"))
            {
                case "viewcount":
                    if (!channel.Online)
                        channel.CheckOnline();
                    else
                        channel.SetViewers(message.Int("viewers"));
                    break;
                case "stream-down":
                    channel.SetOffline();
                    break;
                case "stream-up":
                    channel.CheckOnline();
                    break;
            }
        }
        return Task.CompletedTask;
    }

    private Task ProcessStreamUpdateAsync(long channelId, JsonObject message)
    {
        foreach (var channel in TrackedChannels(channelId))
        {
            Log($"Channel update from websocket: {channel.Name}");
            channel.CheckOnline();
        }
        return Task.CompletedTask;
    }

    private Task ProcessRaidAsync(long channelId, JsonObject message) => Points.JoinRaidAsync(channelId, message);

    private Task ProcessPointsAsync(long userId, JsonObject message) =>
        Points.ProcessAsync(message, id => Watched.FirstOrDefault(w => w.Channel.Id == id).Channel);

    internal void OnChannelUpdate(Channel channel, LiveStream? before, LiveStream? after)
    {
        var watched = Watched.Any(w => ReferenceEquals(w.Channel, channel));
        if (Points.Owner(channel) is { } points)
        {
            points.UpdateStreak();
            if ((before is null) != (after is null))
            {
                Log($"{channel.Name} goes {(after is null ? "OFFLINE" : "ONLINE")}");
                if (after is not null)
                    CheckPointsBadge(channel);
                SyncChannelTopics();
                RequestSwitch();
            }
            else if (watched && after is null)
            {
                RequestSwitch();
            }
            return;
        }
        if (before is null)
        {
            if (after is not null)
            {
                if (ShouldSwitch(channel))
                {
                    Print($"{channel.Name} goes ONLINE, switching...");
                    RequestSwitch();
                }
                else
                {
                    Log($"{channel.Name} goes ONLINE");
                }
            }
        }
        else if (watched && ReferenceEquals(DropWatching, channel))
        {
            if (!CanWatch(channel))
            {
                if (after is null)
                    Print($"{channel.Name} goes OFFLINE, switching...");
                else
                    Log($"{channel.Name} status has been updated, switching...");
                RequestRegather();
            }
        }
        else if (after is not null && ShouldSwitch(channel))
        {
            RequestSwitch();
        }
    }

    private async Task ProcessDropsAsync(long userId, JsonObject message)
    {
        var type = message.Str("type");
        if (type is not ("drop-progress" or "drop-claim"))
            return;
        var data = message["data"];
        var drop = _drops.GetValueOrDefault(data.Str("drop_id"));
        var watching = _watching.Value;
        if (type == "drop-claim")
        {
            if (drop is null)
            {
                Log($"Received a drop claim ID for a non-existing drop: {data.Str("drop_id")}");
                ChangeState(MinerState.InventoryFetch);
                return;
            }
            drop.UpdateClaim(data.Str("drop_instance_id"));
            var campaign = drop.Campaign;
            await drop.ClaimAsync(Token);
            drop.Display();
            await Task.Delay(TimeSpan.FromSeconds(4), Token);
            if (watching is not null)
            {
                for (var attempt = 0; attempt < 8; attempt++)
                {
                    var context = await Twitch.GqlAsync(
                        GqlQueries.CurrentDrop.WithVariables(new JsonObject { ["channelID"] = watching.Id.ToString() }),
                        Token);
                    var current = context["data"]?["currentUser"]?["dropCurrentSession"];
                    if (current is not JsonObject || current.Str("dropID") != drop.Id)
                        break;
                    await Task.Delay(TimeSpan.FromSeconds(2), Token);
                }
            }
            if (campaign.CanEarn(watching))
                RestartWatching();
            else
                ChangeState(MinerState.InventoryFetch);
            return;
        }
        Log($"Drop update from websocket: {drop?.Name ?? "<Unknown>"} ({data.Int("current_progress_min")}/{data.Int("required_progress_min")})");
        if (drop is not null && drop.CanEarn(_watching.Value))
        {
            drop.UpdateMinutes(data.Int("current_progress_min"));
            NoteProgress(drop);
        }
    }

    private async Task ProcessNotificationsAsync(long userId, JsonObject message)
    {
        if (message.Str("type") != "create-notification")
            return;
        var notification = message["data"]?["notification"];
        if (!DropNotificationTypes.Contains(notification.Str("type")))
            return;
        ChangeState(MinerState.InventoryFetch);
        await Twitch.GqlAsync(
            GqlQueries.NotificationsDelete.WithVariables(new JsonObject
            {
                ["input"] = new JsonObject { ["id"] = notification.Str("id") },
            }),
            Token);
    }

    private async Task FetchInventoryAsync(CancellationToken ct)
    {
        Status = "Fetching inventory...";
        var response = await Twitch.GqlAsync(GqlQueries.Inventory, ct);
        var inventory = response["data"]?["currentUser"]?["inventory"] as JsonObject
            ?? throw new MinerException("Twitch returned no inventory");
        var claimedBenefits = new Dictionary<string, DateTimeOffset>();
        foreach (var benefit in inventory["gameEventDrops"].Objects())
            claimedBenefits[benefit.Str("id")] = benefit.Time("lastAwardedAt");
        var inventoryData = new JsonObject();
        foreach (var campaign in inventory["dropCampaignsInProgress"].Objects())
            inventoryData[campaign.Str("id")] = campaign.DeepClone();

        response = await Twitch.GqlAsync(GqlQueries.Campaigns, ct);
        var listings = response["data"]?["currentUser"]?["dropCampaigns"] as JsonArray
            ?? throw new MinerException("Twitch returned no campaign list");
        var available = new JsonObject();
        foreach (var campaign in listings.Objects())
        {
            if (campaign.Str("status") is "ACTIVE" or "UPCOMING")
                available[campaign.Str("id")] = campaign.DeepClone();
        }

        Status = "Fetching campaigns...";
        var cache = await CampaignCache.Shared.ReadAsync(ct);
        var details = new Dictionary<string, JsonObject>();
        var missing = new List<string>();
        foreach (var (id, listing) in available)
        {
            if (cache.Get(id, CampaignCache.Fingerprint(listing!)) is { } cached)
                details[id] = cached;
            else
                missing.Add(id);
        }
        var chunks = missing.Chunk(20).Select(async ids =>
        {
            try
            {
                return await FetchCampaignDetailsAsync(ids, ct);
            }
            catch (GqlException ex)
            {
                Log($"Campaign details unavailable: {ex.Message}");
                return [];
            }
        });
        var fetchedDetails = new Dictionary<string, (string, JsonObject)>();
        foreach (var (id, fetched) in (await Task.WhenAll(chunks)).SelectMany(chunk => chunk))
        {
            details[id] = fetched;
            fetchedDetails[id] = (CampaignCache.Fingerprint(available[id]!), fetched);
        }
        foreach (var id in missing.Where(id => !details.ContainsKey(id)))
        {
            if (cache.Get(id, CampaignCache.Fingerprint(available[id]!), allowStale: true) is { } stale)
                details[id] = stale;
        }
        if (available.Count > 0 && details.Count == 0)
            throw new MinerException("Twitch returned no campaign details");
        await CampaignCache.Shared.UpdateAsync(available.Select(kv => kv.Key), fetchedDetails, ct);
        Log($"Campaign details: {available.Count - missing.Count} cached, {missing.Count} fetched");
        var listed = new JsonObject();
        foreach (var (id, listing) in available)
            listed[id] = details.TryGetValue(id, out var data) ? JsonUtil.Merge((JsonObject)listing!, data) : listing!.DeepClone();
        inventoryData = JsonUtil.Merge(inventoryData, listed);

        var campaigns = new List<DropsCampaign>();
        foreach (var (_, data) in inventoryData)
        {
            if (data?["game"] is not JsonObject)
                continue;
            try
            {
                campaigns.Add(new DropsCampaign(this, data, claimedBenefits));
            }
            catch (Exception ex) when (ex is FormatException or InvalidOperationException or KeyNotFoundException)
            {
                Log($"Skipping malformed campaign {data.Str("id")}: {ex.Message}");
            }
        }
        campaigns.AddRange(await FetchRewardCampaignsAsync(ct));
        campaigns.AddRange(await FetchChannelBadgesAsync(ct));
        campaigns = campaigns
            .OrderByDescending(c => c.Active)
            .OrderBy(c => c.Upcoming ? c.StartsAt : c.EndsAt)
            .OrderByDescending(c => c.Eligible)
            .ToList();

        var unclaimedBefore = _drops.Values.Where(d => !d.IsClaimed).Select(d => d.Id).ToHashSet();
        _drops.Clear();
        Campaigns.Clear();
        _maintenanceTriggers.Clear();
        var triggers = new HashSet<DateTimeOffset>();
        // Starts and ends before the next regular update get their own update.
        var nextUpdate = DateTimeOffset.UtcNow + Settings.CampaignUpdateInterval;
        foreach (var campaign in campaigns)
        {
            foreach (var drop in campaign.Drops)
                _drops[drop.Id] = drop;
            if (campaign.CanEarnWithin(nextUpdate))
                triggers.UnionWith(campaign.TimeTriggers);
            Campaigns[campaign.Id] = campaign;
        }
        _inventory = campaigns;
        LastUpdated = DateTimeOffset.UtcNow;
        foreach (var drop in campaigns.SelectMany(c => c.Drops).Where(d => d.IsClaimed))
        {
            if (unclaimedBefore.Contains(drop.Id) || AwardedSince(drop, claimedBenefits, _startedAt))
                OnDropClaimed(drop);
        }
        await PollRewardProgressAsync(null, ct);
        await PollBadgeChannelsAsync(ct);
        await LoadPointsChannelsAsync(ct);
        InventoryChanged?.Invoke(this, EventArgs.Empty);
        await PollSingleChannelsAsync(ct);

        var now = DateTimeOffset.UtcNow;
        foreach (var trigger in triggers.Where(t => t > now).Order())
            _maintenanceTriggers.Enqueue(trigger);
        _maintenanceCts?.Cancel();
        var maintenanceCts = CancellationTokenSource.CreateLinkedTokenSource(ct);
        _maintenanceCts = maintenanceCts;
        RunCritical(async () =>
        {
            try
            {
                await MaintenanceAsync(maintenanceCts.Token);
            }
            catch (OperationCanceledException) when (maintenanceCts.IsCancellationRequested)
            {
            }
        });
    }

    private async Task<List<DropsCampaign>> FetchRewardCampaignsAsync(CancellationToken ct)
    {
        JsonObject response;
        try
        {
            response = await Twitch.GqlAsync(GqlQueries.RewardCampaigns, ct);
        }
        catch (GqlException ex)
        {
            Log($"Reward campaigns unavailable: {ex.Message}");
            return [];
        }
        var campaigns = new List<DropsCampaign>();
        foreach (var reward in response["data"]?["rewardCampaignsAvailableToUser"].Objects() ?? [])
        {
            try
            {
                if (DropsCampaign.FromRewardCampaign(reward) is { } data)
                    campaigns.Add(new DropsCampaign(this, data, new Dictionary<string, DateTimeOffset>()));
            }
            catch (Exception ex) when (ex is FormatException or InvalidOperationException or KeyNotFoundException)
            {
                Log($"Skipping malformed reward campaign {reward.Str("id")}: {ex.Message}");
            }
        }
        return campaigns;
    }

    private async Task<bool> PollRewardProgressAsync(Channel? channel, CancellationToken ct)
    {
        if (!_inventory.Any(c => c.IsReward))
            return false;
        var channelId = channel?.Id;
        if (channelId is null)
        {
            if (_inventory.FirstOrDefault(c => c.IsReward && !c.IsChannelBadge)?.Game is not { } game)
                return false;
            try
            {
                channelId = (await GetLiveStreamsAsync(game, ct, dropsOnly: false)).FirstOrDefault()?.Id;
            }
            catch (MinerException ex)
            {
                Log($"Reward progress unavailable: {ex.Message}");
            }
            if (channelId is null)
                return false;
        }
        _lastRewardPoll = DateTimeOffset.UtcNow;
        _lastRewardPollChannel = channelId.Value;
        var watchedBefore = channel is not null && GetActiveCampaign(channel) is { IsReward: true };
        if (!await ApplyChannelProgressAsync(channelId.Value, ct))
            return false;
        return watchedBefore && !CanWatch(channel!);
    }

    private async Task PollBadgeChannelsAsync(CancellationToken ct)
    {
        var channelIds = _inventory
            .Where(c => c.IsChannelBadge)
            .Select(c => c.AllowedChannels[0].Id)
            .Distinct()
            .ToList();
        foreach (var channelId in channelIds)
            await ApplyChannelProgressAsync(channelId, ct);
    }

    private static bool AwardedSince(TimedDrop drop, Dictionary<string, DateTimeOffset> claimedBenefits, DateTimeOffset since) =>
        drop.Benefits.Any(b => claimedBenefits.TryGetValue(b.Id, out var at) && at >= since && drop.StartsAt <= at && at < drop.EndsAt);

    private async Task<bool> ApplyChannelProgressAsync(long channelId, CancellationToken ct)
    {
        JsonObject response;
        try
        {
            response = await Twitch.GqlAsync(
                GqlQueries.ChannelCampaignsProgress.WithVariables(new JsonObject { ["channelID"] = channelId.ToString() }), ct);
        }
        catch (GqlException ex)
        {
            Log($"Reward progress unavailable: {ex.Message}");
            return false;
        }
        foreach (var data in response["data"]?["channelDropCampaignsProgress"].Objects() ?? [])
        {
            if (Campaigns.GetValueOrDefault(data.Str("id")) is not { IsReward: true } campaign)
                continue;
            foreach (var group in data["rewardGroups"].Objects())
            {
                if (campaign.GetDrop(group.Str("id")) is not { } drop)
                    continue;
                var wasClaimed = drop.IsClaimed;
                drop.ApplyRewardProgress(group["self"]);
                if (!campaign.IsChannelBadge)
                    continue;
                if (!drop.IsClaimed)
                    _badgeDropsInProgress.Add(drop.Id);
                else if (!wasClaimed && _badgeDropsInProgress.Remove(drop.Id))
                    OnDropClaimed(drop);
            }
        }
        RemoveEarnedBadgeChannels();
        return true;
    }

    private void RemoveEarnedBadgeChannels()
    {
        foreach (var entry in Settings.BadgeChannels.ToList())
        {
            var campaigns = _inventory.Where(c => c.IsChannelBadge && c.AllowedChannels[0].Id == entry.Id).ToList();
            if (campaigns.Count == 0 || !campaigns.All(c => c.Drops.All(d => d.IsClaimed)))
                continue;
            Settings.BadgeChannels.Remove(entry);
            Print($"Channel badge earned on {campaigns[0].AllowedChannels[0].Name}, removing the channel from the list");
            OnChannelsChanged();
        }
    }

    private async Task<JsonObject?> FetchOwnedCampaignsAsync(IEnumerable<string> channelIds, CancellationToken ct)
    {
        var idList = new JsonArray(channelIds.Select(id => (JsonNode?)JsonValue.Create(id)).ToArray());
        return (await Twitch.AnonymousGqlAsync(
                [GqlQueries.ChannelOwnedCampaigns.WithVariables(new JsonObject { ["channelIDs"] = idList })], ct))
            .FirstOrDefault();
    }

    /// <summary>Checks the given points channels for watch badges if they are live, see <see cref="CheckPointsBadge"/>.</summary>
    public void CheckLiveBadges(IReadOnlyCollection<long> ids)
    {
        foreach (var points in Points.Channels.Where(p => p.Channel.Online && ids.Contains(p.Channel.Id)))
            CheckPointsBadge(points.Channel);
    }

    /// <summary>Adds a points channel to the channel badges if it has a watch badge that isn't earned yet.</summary>
    internal void CheckPointsBadge(Channel channel)
    {
        if (!WantsBadgeCheck(channel) || !_badgeChecks.Add(channel.Id))
            return;
        Run(async () =>
        {
            try
            {
                if (await HasUnearnedBadgeAsync(channel, Token) && WantsBadgeCheck(channel))
                {
                    var entry = new ChannelEntry { Id = channel.Id };
                    entry.Update(channel.Login, channel.Name, _avatars.GetValueOrDefault(channel.Login));
                    Settings.BadgeChannels.Add(entry);
                    Print($"{channel.Name} has a channel badge, adding it to the channel badges");
                    OnChannelsChanged();
                    RefreshInventory();
                }
            }
            catch (Exception ex) when (ex is MinerException or HttpRequestException
                || (ex is OperationCanceledException && !Token.IsCancellationRequested))
            {
                Log($"Badge check failed for {channel.Login}: {ex.Message}");
            }
            finally
            {
                _badgeChecks.Remove(channel.Id);
            }
        });
    }

    private bool WantsBadgeCheck(Channel channel) =>
        !Settings.Paused
        && Settings.PointsOptions(channel.Id).Badge && Settings.BadgeChannels.All(c => c.Id != channel.Id);

    private async Task<bool> HasUnearnedBadgeAsync(Channel channel, CancellationToken ct)
    {
        var owned = await FetchOwnedCampaignsAsync([channel.Id.ToString()], ct);
        var groups = new HashSet<string>();
        foreach (var campaign in owned?["data"]?["channelOwnedDropCampaigns"].Objects().SelectMany(o => o["campaigns"].Objects()) ?? [])
        {
            if (campaign.Str("status") != "ACTIVE"
                || DropsCampaign.FromChannelBadgeCampaign(campaign, new JsonObject { ["id"] = channel.Id.ToString(), ["login"] = channel.Login }) is not { } data)
                continue;
            groups.UnionWith(data["timeBasedDrops"].Objects().Select(d => d.Str("id")));
        }
        if (groups.Count == 0)
            return false;
        var progress = await Twitch.GqlAsync(
            GqlQueries.ChannelCampaignsProgress.WithVariables(new JsonObject { ["channelID"] = channel.Id.ToString() }), ct);
        var claimed = progress["data"]?["channelDropCampaignsProgress"].Objects()
            .SelectMany(c => c["rewardGroups"].Objects())
            .Where(g => g["self"]?.StrOrNull("status") is "CLAIMED" or "FULFILLED")
            .Select(g => g.Str("id"))
            .ToHashSet() ?? [];
        return !groups.IsSubsetOf(claimed);
    }

    private async Task<List<DropsCampaign>> FetchChannelBadgesAsync(CancellationToken ct)
    {
        var entries = Settings.BadgeChannels.ToList();
        if (entries.Count == 0)
        {
            _unknownBadgeChannels = [];
            _checkedBadgeChannels = [];
            return [];
        }
        try
        {
            var ids = entries.Select(c => c.Id).ToList();
            var users = (await LookUpUsersAsync(ids, ct)).DistinctBy(u => u.Str("id")).ToDictionary(u => u.Str("id"));
            _unknownBadgeChannels = ids.Where(id => !users.ContainsKey(id.ToString())).ToHashSet();
            _checkedBadgeChannels = ids.ToHashSet();
            var changed = false;
            foreach (var entry in entries)
            {
                if (users.GetValueOrDefault(entry.Id.ToString()) is { } user)
                    changed |= UpdateEntry(entry, user);
            }
            if (changed)
                OnChannelsChanged();
            if (users.Count == 0)
                return [];
            var response = await FetchOwnedCampaignsAsync(users.Keys, ct);
            var campaigns = new List<DropsCampaign>();
            foreach (var owned in response?["data"]?["channelOwnedDropCampaigns"].Objects() ?? [])
            {
                if (users.GetValueOrDefault(owned["channel"].Str("id")) is not { } user)
                    continue;
                foreach (var campaign in owned["campaigns"].Objects())
                {
                    if (DropsCampaign.FromChannelBadgeCampaign(campaign, user) is { } data)
                        campaigns.Add(new DropsCampaign(this, data, new Dictionary<string, DateTimeOffset>()));
                }
            }
            return campaigns;
        }
        catch (Exception ex) when (ex is not OperationCanceledException || !ct.IsCancellationRequested)
        {
            Log(ex.ToString());
            Print($"Channel badges unavailable: {ex.Message}");
            return [];
        }
    }

    private async Task<Dictionary<string, JsonObject>> FetchCampaignDetailsAsync(string[] ids, CancellationToken ct)
    {
        var userLogin = Twitch.Auth.UserId.ToString();
        var responses = await Twitch.GqlAsync(
            ids.Select(id => GqlQueries.CampaignDetails.WithVariables(new JsonObject
            {
                ["channelLogin"] = userLogin,
                ["dropID"] = id,
            })).ToList(),
            ct);
        var details = new Dictionary<string, JsonObject>();
        foreach (var response in responses)
        {
            if (response["data"]?["user"]?["dropCampaign"] is JsonObject campaign)
                details[campaign.Str("id")] = (JsonObject)campaign.DeepClone();
        }
        return details;
    }

    private bool IsRewardGame(Game game) => _inventory.Any(c => c.IsReward && c.Game.Equals(game));

    private async Task<List<Channel>> GetLiveStreamsAsync(Game game, CancellationToken ct, bool dropsOnly = true)
    {
        JsonObject response;
        try
        {
            var operation = GqlQueries.GameDirectory.WithVariables(new JsonObject
            {
                ["limit"] = ChannelsPerGame,
                ["slug"] = game.Slug,
                ["options"] = new JsonObject
                {
                    ["includeRestricted"] = new JsonArray("SUB_ONLY_LIVE"),
                    ["systemFilters"] = dropsOnly ? new JsonArray("DROPS_ENABLED") : new JsonArray(),
                },
            });
            response = (await Twitch.AnonymousGqlAsync([operation], ct)).FirstOrDefault()
                ?? throw new GqlException("Empty response");
        }
        catch (Exception ex) when (ex is GqlException or HttpRequestException)
        {
            throw new MinerException($"Game: {game.Slug}", ex);
        }
        return response["data"]?["game"]?["streams"]?["edges"].Objects()
            .Select(edge => edge["node"])
            .Where(node => node?["broadcaster"] is JsonObject)
            .Select(node => Channel.FromDirectory(this, node!, dropsEnabled: dropsOnly))
            .ToList() ?? [];
    }

    private async Task BulkCheckOnlineAsync(IReadOnlyCollection<Channel> channels, CancellationToken ct)
    {
        if (channels.Count == 0)
            return;
        var streams = new Dictionary<long, JsonNode>();
        var streamResponses = await Task.WhenAll(
            channels.Select(c => c.StreamGql).Chunk(20).Select(chunk => Twitch.AnonymousGqlAsync(chunk, ct)));
        foreach (var response in streamResponses.SelectMany(r => r))
        {
            if (response["data"]?["user"] is JsonObject user)
                streams[user.Long("id")] = user;
        }

        var availableDrops = new Dictionary<long, List<JsonNode>>();
        if (Settings.AvailableDropsCheck)
        {
            var operations = streams
                .Where(kv => kv.Value["stream"] is JsonObject)
                .Select(kv => GqlQueries.AvailableDrops.WithVariables(new JsonObject { ["channelID"] = kv.Key.ToString() }));
            var availableResponses = await Task.WhenAll(operations.Chunk(20).Select(chunk => Twitch.AnonymousGqlAsync(chunk, ct)));
            foreach (var response in availableResponses.SelectMany(r => r))
            {
                if (response["data"]?["channel"] is JsonObject info)
                    availableDrops[info.Long("id")] = info["viewerDropCampaigns"].Objects().Cast<JsonNode>().ToList();
            }
        }

        foreach (var channel in channels)
        {
            if (streams.TryGetValue(channel.Id, out var data) && data["stream"] is JsonObject)
                channel.ExternalUpdate(data, availableDrops.GetValueOrDefault(channel.Id) ?? []);
        }
    }
}
