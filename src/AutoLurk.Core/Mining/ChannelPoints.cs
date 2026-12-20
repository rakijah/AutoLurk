using System.Text.Json.Nodes;
using AutoLurk.Core.Models;
using AutoLurk.Core.Twitch;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Mining;

public sealed record PointsEarned(long ChannelId, string Login, string Name, int Points, string Reason);

public sealed class ChannelPoints(Miner miner)
{
    public const string StreakReason = "WATCH_STREAK";
    public const string ClaimReason = "CLAIM";
    public const string WatchReasonCode = "WATCH";
    public const string RaidReason = "RAID";

    private readonly Dictionary<long, int> _balances = [];
    private readonly HashSet<long> _claims = [];
    private readonly Dictionary<long, string> _raidIds = [];
    private readonly HashSet<long> _raids = [];
    private List<PointsChannel> _channels = [];
    private HashSet<long> _unknown = [];
    private HashSet<long> _checked = [];

    /// <summary>The channels from <see cref="Settings.AppSettings.PointsChannels"/> that Twitch knows, in list order.</summary>
    public IReadOnlyList<PointsChannel> Channels => _channels;

    public IReadOnlySet<long> UnknownIds => _unknown;
    public IReadOnlySet<long> CheckedIds => _checked;

    public int? Balance(long channelId) => _balances.TryGetValue(channelId, out var balance) ? balance : null;

    public PointsChannel? Get(long channelId) => _channels.FirstOrDefault(p => p.Channel.Id == channelId);

    internal PointsChannel? Owner(Channel channel) => _channels.FirstOrDefault(p => ReferenceEquals(p.Channel, channel));

    internal IEnumerable<PointsChannel> StreakCandidates() =>
        _channels.Where(p => p.StreakPending && miner.Settings.PointsOptions(p.Channel.Id).Streak);

    internal IEnumerable<PointsChannel> PointsCandidates() =>
        _channels.Where(p => p.Channel.Online && miner.Settings.PointsOptions(p.Channel.Id).Points);

    /// <returns>The channels that are no longer in the list.</returns>
    internal async Task<List<Channel>> LoadAsync(CancellationToken ct)
    {
        var entries = miner.Settings.PointsChannels.ToList();
        var removed = new List<Channel>();
        if (entries.Count == 0)
        {
            removed.AddRange(_channels.Select(p => p.Channel));
            _channels = [];
            _unknown = [];
            _checked = [];
            return removed;
        }
        var users = (await miner.LookUpUsersAsync(entries.Select(c => c.Id), ct))
            .DistinctBy(u => u.Long("id"))
            .ToDictionary(u => u.Long("id"));
        _unknown = entries.Select(c => c.Id).Except(users.Keys).ToHashSet();
        _checked = entries.Select(c => c.Id).ToHashSet();
        var channels = new List<PointsChannel>();
        var changed = false;
        foreach (var entry in entries)
        {
            if (!users.TryGetValue(entry.Id, out var user))
                continue;
            changed |= miner.UpdateEntry(entry, user);
            // A renamed channel gets a new Channel, which uses the login for streams.
            channels.Add(Get(entry.Id) is { } known && known.Channel.Login == entry.Login
                ? known
                : new PointsChannel(Channel.FromUser(miner, entry.Id, entry.Login, entry.Name)));
        }
        if (changed)
            miner.OnChannelsChanged();
        removed.AddRange(_channels.Except(channels).Select(p => p.Channel));
        foreach (var channel in removed)
            channel.Remove();
        _channels = channels;
        await LoadStreakSettingsAsync(ct);
        await PollAsync(ct);
        return removed;
    }

    internal void Reorder()
    {
        var order = miner.Settings.PointsChannels.Select(c => c.Id).ToList();
        _channels = _channels.OrderBy(p => order.IndexOf(p.Channel.Id) is var index and >= 0 ? index : int.MaxValue).ToList();
    }

    /// <returns>True if a channel went online or offline.</returns>
    internal async Task<bool> PollAsync(CancellationToken ct)
    {
        if (_channels.Count == 0)
            return false;
        var responses = await Task.WhenAll(
            _channels.Select(p => p.Channel.StreamGql).Chunk(20).Select(chunk => miner.Twitch.AnonymousGqlAsync(chunk, ct)));
        var users = new Dictionary<long, JsonNode>();
        foreach (var response in responses.SelectMany(r => r))
        {
            if (response["data"]?["user"] is JsonObject user)
                users[user.Long("id")] = user;
        }
        var changed = false;
        foreach (var points in _channels)
        {
            var wasOnline = points.Channel.Online;
            points.Channel.ApplyStatus(users.GetValueOrDefault(points.Channel.Id));
            points.UpdateStreak();
            changed |= wasOnline != points.Channel.Online;
            if (!wasOnline && points.Channel.Online)
                miner.CheckPointsBadge(points.Channel);
        }
        try
        {
            await RefreshAsync(ct);
        }
        catch (Exception ex) when (ex is MinerException or HttpRequestException
            || (ex is OperationCanceledException && !ct.IsCancellationRequested))
        {
            miner.Log($"Channel points refresh failed: {ex.Message}");
        }
        return changed;
    }

    internal async Task RefreshAsync(CancellationToken ct)
    {
        await LoadContextAsync(ct);
        await RefreshStreaksAsync(ct);
    }

    private async Task LoadStreakSettingsAsync(CancellationToken ct)
    {
        var operations = _channels
            .Select(p => GqlQueries.WatchStreakSettings.WithVariables(new JsonObject { ["channelID"] = p.Channel.Id.ToString() }))
            .ToList();
        try
        {
            var responses = await Task.WhenAll(operations.Chunk(20).Select(chunk => miner.Twitch.AnonymousGqlAsync(chunk, ct)));
            foreach (var settings in responses.SelectMany(r => r).Select(r => r["data"]?["channelViewerMilestoneSettings"]))
            {
                if (settings is JsonObject && Get(settings.Long("id")) is { } points)
                    points.SetStreaksDisabled(settings.Bool("isWatchStreakOptOut"));
            }
        }
        catch (GqlException ex)
        {
            miner.Log($"Watch streak settings unavailable: {ex.Message}");
        }
    }

    internal async Task RefreshStreaksAsync(CancellationToken ct)
    {
        if (_channels.Count == 0)
            return;
        JsonObject response;
        try
        {
            response = await miner.Twitch.GqlAsync(GqlQueries.WatchStreaks, ct);
        }
        catch (GqlException ex)
        {
            miner.Log($"Watch streaks unavailable: {ex.Message}");
            return;
        }
        var starts = await StreamStartsAsync(ct);
        var streaks = (response["data"]?["batchGetWatchStreaks"].Objects() ?? [])
            .Where(s => s["channel"] is JsonObject)
            .ToDictionary(s => s["channel"].Long("id"));
        var changed = false;
        foreach (var points in _channels)
        {
            var before = points.Streak;
            if (streaks.TryGetValue(points.Channel.Id, out var streak))
            {
                var earnedThisStream = starts.TryGetValue(points.Channel.Id, out var start)
                    && streak.StrOrNull("achievedAt") is not null
                    && streak.Time("achievedAt") >= start;
                points.ApplyStreak(streak.Int("value"), earnedThisStream);
            }
            else
            {
                points.ApplyStreak(0, earnedThisStream: false);
            }
            OnStreakTransition(points, before);
            changed |= before != points.Streak;
        }
        if (changed)
            miner.OnStreakChanged();
    }

    private void OnStreakTransition(PointsChannel points, StreakState before)
    {
        if (before != StreakState.Pending || points.Streak != StreakState.Earned)
            return;
        var count = points.StreakCount is { } value ? $" ({value} in a row)" : "";
        miner.Print($"Watch streak kept on {points.Channel.Name}{count}");
        miner.OnStreakKept(points.Channel);
    }

    private async Task<Dictionary<long, DateTimeOffset>> StreamStartsAsync(CancellationToken ct)
    {
        var live = _channels.Where(p => p.Channel.Online).Select(p => (JsonNode?)JsonValue.Create(p.Channel.Id.ToString())).ToArray();
        if (live.Length == 0)
            return [];
        var response = (await miner.Twitch.AnonymousGqlAsync(
            [GqlQueries.StreamStarts.WithVariables(new JsonObject { ["ids"] = new JsonArray(live) })], ct)).FirstOrDefault();
        return (response?["data"]?["users"].Objects() ?? [])
            .Where(u => u["stream"] is JsonObject)
            .ToDictionary(u => u.Long("id"), u => u["stream"].Time("createdAt"));
    }

    private async Task LoadContextAsync(CancellationToken ct)
    {
        // Claims only appear while a channel is live, so offline channels are only loaded once for their balance.
        var operations = _channels
            .Where(p => p.Channel.Online || !_balances.ContainsKey(p.Channel.Id))
            .Select(p => GqlQueries.ChannelPointsContext.WithVariables(new JsonObject { ["channelLogin"] = p.Channel.Login }))
            .ToList();
        List<PointsContextData> responses;
        try
        {
            responses = (await Task.WhenAll(operations.Chunk(20).Select(chunk =>
                    miner.Twitch.GqlAsync(chunk, CoreJsonContext.Default.ListGqlResponsePointsContextData, ct))))
                .SelectMany(r => r)
                .ToList();
        }
        catch (GqlException ex)
        {
            miner.Log($"Channel points unavailable: {ex.Message}");
            return;
        }
        foreach (var response in responses)
        {
            if (response.Community?.Channel is not { } channel || Get(channel.Id) is not { } points)
                continue;
            if (channel.Self?.CommunityPoints is not { } context)
                continue;
            _balances[points.Channel.Id] = context.Balance;
            if (context.AvailableClaim is { } claim)
                await ClaimAsync(points.Channel.Id, claim.Id ?? "", ct);
        }
    }

    private async Task ClaimAsync(long channelId, string claimId, CancellationToken ct)
    {
        // Listed channels with Points unticked are skipped; channels watched for a drop are always claimed.
        if (claimId.Length == 0 || (Get(channelId) is { } points && !miner.Settings.PointsOptions(points.Channel.Id).Points))
            return;
        try
        {
            await miner.Twitch.GqlAsync(GqlQueries.ClaimCommunityPoints.WithVariables(new JsonObject
            {
                ["input"] = new JsonObject { ["channelID"] = channelId.ToString(), ["claimID"] = claimId },
            }), ct);
            _claims.Add(channelId);
        }
        catch (GqlException ex)
        {
            miner.Log($"Bonus claim failed: {ex.Message}");
        }
    }

    internal async Task JoinRaidAsync(long channelId, JsonObject message)
    {
        if (message.Str("type") != "raid_update_v2" || message["raid"] is not JsonObject raid)
            return;
        var raidId = raid.Str("id");
        if (raidId.Length == 0
            || Get(channelId) is not { } points
            || !miner.Settings.PointsOptions(points.Channel.Id).Points
            || _raidIds.GetValueOrDefault(channelId) == raidId)
            return;
        _raidIds[channelId] = raidId;
        try
        {
            await miner.Twitch.GqlAsync(GqlQueries.JoinRaid.WithVariables(new JsonObject
            {
                ["input"] = new JsonObject { ["raidID"] = raidId },
            }), miner.Token);
        }
        catch (GqlException ex)
        {
            miner.Log($"Raid join failed: {ex.Message}");
            return;
        }
        _raids.Add(channelId);
        miner.Print($"Joining raid from {points.Channel.Name} to {raid.StrOrNull("target_display_name") ?? raid.Str("target_login")}");
    }

    internal async Task ProcessAsync(JsonObject message, Func<long, Channel?> watched)
    {
        var data = message["data"];
        switch (message.Str("type"))
        {
            case "points-earned":
            {
                var channelId = data.Long("channel_id");
                var gain = data?["point_gain"];
                var reason = gain.Str("reason_code");
                var amount = gain.Int("total_points");
                if (data?["balance"] is JsonObject balance)
                    _balances[channelId] = balance.Int("balance");
                var points = Get(channelId);
                if (reason == StreakReason && points is not null)
                {
                    var before = points.Streak;
                    points.OnStreakEarned();
                    OnStreakTransition(points, before);
                    miner.OnStreakChanged();
                }
                var bonus = (reason == ClaimReason && _claims.Remove(channelId))
                    || (reason == RaidReason && _raids.Remove(channelId));
                var watchedChannel = watched(channelId);
                if (watchedChannel is null && reason == WatchReasonCode)
                    await miner.OnOutsidePointsAsync(channelId, points?.Channel);
                var earnedHere = watchedChannel is not null || bonus
                    || (reason == StreakReason && points is not null && !miner.IsWatchedOutside(channelId));
                if (!earnedHere || (watchedChannel ?? points?.Channel) is not { } channel)
                    return;
                miner.Log($"+{amount} channel points on {channel.Name}: {reason}");
                if (reason == StreakReason)
                    miner.Print($"Watch streak bonus on {channel.Name}: +{amount} channel points");
                else if (reason == ClaimReason)
                    miner.Print($"Bonus claimed on {channel.Name}: +{amount} channel points");
                else if (reason == RaidReason)
                    miner.Print($"Raid bonus on {channel.Name}: +{amount} channel points");
                if (points is not null)
                    miner.OnPointsEarned(new PointsEarned(channelId, channel.Login, channel.Name, amount, reason));
                break;
            }
            case "claim-available":
            {
                var claim = data?["claim"];
                var channelId = claim.Long("channel_id");
                if (watched(channelId) is not null || Get(channelId) is not null)
                    await ClaimAsync(channelId, claim.Str("id"), miner.Token);
                break;
            }
        }
    }

    /// <returns>True if a streak was given up on.</returns>
    internal bool AddWatched(long channelId, TimeSpan watched)
    {
        if (Get(channelId) is not { } points || !points.AddWatched(watched))
            return false;
        miner.Print($"No watch streak on {points.Channel.Name} for this stream");
        return true;
    }
}
