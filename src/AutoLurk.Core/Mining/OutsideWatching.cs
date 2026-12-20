namespace AutoLurk.Core.Mining;

public enum OutsideKind { Drop, Points }

/// <summary>A channel the account watches somewhere other than AutoLurk.</summary>
public sealed record OutsideWatch(long ChannelId, string Login, string Name, OutsideKind Kind);

internal sealed class OutsideWatching
{
    // Watch points arrive about every 5 minutes.
    private static readonly TimeSpan PointsTimeout = TimeSpan.FromMinutes(11);
    // Points can arrive a little after AutoLurk stops watching a channel.
    private static readonly TimeSpan RecentWatch = TimeSpan.FromMinutes(7);

    private readonly Lock _lock = new();
    private readonly Dictionary<long, DateTimeOffset> _minerWatched = [];
    private readonly Dictionary<long, (OutsideWatch Watch, DateTimeOffset Seen)> _points = [];
    private OutsideWatch? _drop;

    public IReadOnlyList<OutsideWatch> Current
    {
        get
        {
            lock (_lock)
            {
                var list = _points.Values.Select(p => p.Watch).ToList();
                if (_drop is not null)
                    list.Insert(0, _drop);
                return list;
            }
        }
    }

    public int PointsCount
    {
        get { lock (_lock) return _points.Count; }
    }

    public bool IsWatched(long channelId)
    {
        lock (_lock)
            return _points.ContainsKey(channelId);
    }

    public void MinerWatched(long channelId)
    {
        lock (_lock)
            _minerWatched[channelId] = DateTimeOffset.UtcNow;
    }

    public bool MinerWatchedRecently(long channelId)
    {
        lock (_lock)
            return _minerWatched.TryGetValue(channelId, out var at) && DateTimeOffset.UtcNow - at < RecentWatch;
    }

    /// <returns>True if the channel wasn't known to be watched outside yet.</returns>
    public bool AddPoints(OutsideWatch watch)
    {
        lock (_lock)
        {
            var added = !_points.ContainsKey(watch.ChannelId);
            _points[watch.ChannelId] = (watch, DateTimeOffset.UtcNow);
            return added;
        }
    }

    /// <returns>True if the drop channel changed.</returns>
    public bool SetDrop(OutsideWatch? watch)
    {
        lock (_lock)
        {
            if (_drop?.ChannelId == watch?.ChannelId)
                return false;
            _drop = watch;
            return true;
        }
    }

    /// <returns>The channels no longer earning points outside.</returns>
    public List<OutsideWatch> Expire()
    {
        lock (_lock)
        {
            var now = DateTimeOffset.UtcNow;
            var expired = _points.Values.Where(p => now - p.Seen >= PointsTimeout).Select(p => p.Watch).ToList();
            foreach (var watch in expired)
                _points.Remove(watch.ChannelId);
            return expired;
        }
    }
}
