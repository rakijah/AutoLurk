namespace AutoLurk.Core.Util;

public sealed class AsyncManualResetEvent
{
    private volatile TaskCompletionSource _tcs = NewSource();

    public bool IsSet => _tcs.Task.IsCompleted;

    public Task WaitAsync(CancellationToken cancellationToken = default) => _tcs.Task.WaitAsync(cancellationToken);

    public async Task<bool> WaitAsync(TimeSpan timeout, CancellationToken cancellationToken = default)
    {
        if (timeout <= TimeSpan.Zero)
            return IsSet;
        try
        {
            await _tcs.Task.WaitAsync(timeout, cancellationToken);
            return true;
        }
        catch (TimeoutException)
        {
            return false;
        }
    }

    public void Set() => _tcs.TrySetResult();

    public void Reset()
    {
        while (true)
        {
            var current = _tcs;
            if (!current.Task.IsCompleted || Interlocked.CompareExchange(ref _tcs, NewSource(), current) == current)
                return;
        }
    }

    private static TaskCompletionSource NewSource() => new(TaskCreationOptions.RunContinuationsAsynchronously);
}
