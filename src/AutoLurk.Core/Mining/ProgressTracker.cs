using AutoLurk.Core.Models;

namespace AutoLurk.Core.Mining;

public sealed class ProgressTracker
{
    private static readonly TimeSpan Minute = TimeSpan.FromMinutes(1);
    private static readonly TimeSpan AlmostDone = TimeSpan.FromSeconds(10);

    private DateTimeOffset? _minuteEndsAt;

    public TimedDrop? Drop { get; private set; }

    public bool MinuteAlmostDone => _minuteEndsAt is not { } end || end - DateTimeOffset.UtcNow <= AlmostDone;

    public void Display(TimedDrop? drop, bool countdown = true)
    {
        StopTimer();
        Drop = drop;
        if (drop is not null && countdown)
            StartTimer();
    }

    private void StartTimer()
    {
        if (_minuteEndsAt > DateTimeOffset.UtcNow)
            return;
        _minuteEndsAt = Drop is { RemainingMinutes: > 0 } ? DateTimeOffset.UtcNow + Minute : null;
    }

    public void StopTimer() => _minuteEndsAt = null;
}
