using AutoLurk.Core.Models;

namespace AutoLurk.Core.Mining;

public enum StreakState
{
    Unknown,
    Pending,
    Earned,
    Missed,
    NotGiven,
    Disabled,
}

public sealed class PointsChannel(Channel channel)
{
    // A stream that comes back this soon after going offline continues the same streak.
    private static readonly TimeSpan StreakRestartGap = TimeSpan.FromMinutes(30);
    // Twitch gives the streak within 10 minutes; without the streak query, a streak kept elsewhere would never end.
    private static readonly TimeSpan StreakWatchLimit = TimeSpan.FromMinutes(15);
    private static readonly TimeSpan CheckedStreakWatchLimit = TimeSpan.FromMinutes(30);

    private long _streakBroadcast;
    private TimeSpan _streakWatched;
    private DateTimeOffset? _offlineAt;

    public Channel Channel { get; } = channel;
    public StreakState Streak { get; private set; }
    public int? StreakCount { get; private set; }
    public bool StreaksDisabled { get; private set; }

    public bool StreakPending => Channel.Online && Streak == StreakState.Pending;

    internal void UpdateStreak()
    {
        if (StreaksDisabled)
        {
            Streak = StreakState.Disabled;
            return;
        }
        if (Channel.BroadcastId is not { } broadcast)
        {
            _offlineAt ??= DateTimeOffset.UtcNow;
            if (Streak == StreakState.Pending && _streakBroadcast != 0)
                Streak = StreakState.Missed;
            return;
        }
        var resumed = _offlineAt is { } offlineAt && DateTimeOffset.UtcNow - offlineAt < StreakRestartGap;
        _offlineAt = null;
        if (broadcast == _streakBroadcast)
            return;
        _streakBroadcast = broadcast;
        if (resumed && Streak is StreakState.Earned or StreakState.NotGiven)
            return;
        _streakWatched = TimeSpan.Zero;
        Streak = StreakState.Pending;
    }

    internal void SetStreaksDisabled(bool disabled)
    {
        StreaksDisabled = disabled;
        if (disabled)
            Streak = StreakState.Disabled;
        else if (Streak == StreakState.Disabled)
            Streak = StreakState.Unknown;
        UpdateStreak();
    }

    /// <param name="earnedThisStream">True if the streak's last increase was during the current stream.</param>
    internal void ApplyStreak(int count, bool earnedThisStream)
    {
        StreakCount = count;
        if (earnedThisStream && Streak is StreakState.Pending or StreakState.NotGiven or StreakState.Unknown)
            Streak = StreakState.Earned;
    }

    /// <returns>True if the streak was given up on.</returns>
    internal bool AddWatched(TimeSpan watched)
    {
        if (!StreakPending)
            return false;
        _streakWatched += watched;
        if (_streakWatched < (StreakCount is null ? StreakWatchLimit : CheckedStreakWatchLimit))
            return false;
        Streak = StreakState.NotGiven;
        return true;
    }

    internal void OnStreakEarned()
    {
        if (Streak == StreakState.Pending && StreakCount is { } count)
            StreakCount = count + 1;
        Streak = StreakState.Earned;
    }
}
