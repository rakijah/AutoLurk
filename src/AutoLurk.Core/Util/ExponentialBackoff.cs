namespace AutoLurk.Core.Util;

public sealed class ExponentialBackoff(double maximumSeconds = 300, double @base = 2, double variance = 0.1)
{
    public int Steps { get; private set; }

    public TimeSpan Next()
    {
        var factor = 1 - variance + Random.Shared.NextDouble() * 2 * variance;
        var value = Math.Pow(@base, Steps) * factor;
        if (value > maximumSeconds)
            return TimeSpan.FromSeconds(maximumSeconds);
        Steps++;
        return TimeSpan.FromSeconds(value);
    }

    public void Reset() => Steps = 0;
}
