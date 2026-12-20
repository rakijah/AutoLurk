namespace AutoLurk.Core.Util;

public sealed class RateLimiter(int capacity, TimeSpan window)
{
    private readonly SemaphoreSlim _concurrency = new(capacity, capacity);
    private readonly SemaphoreSlim _windowLock = new(1, 1);
    private readonly Queue<DateTime> _stamps = new();

    public async Task<IDisposable> AcquireAsync(CancellationToken cancellationToken)
    {
        await _concurrency.WaitAsync(cancellationToken);
        try
        {
            await _windowLock.WaitAsync(cancellationToken);
            try
            {
                while (true)
                {
                    var now = DateTime.UtcNow;
                    while (_stamps.Count > 0 && now - _stamps.Peek() >= window)
                        _stamps.Dequeue();
                    if (_stamps.Count < capacity)
                    {
                        _stamps.Enqueue(now);
                        break;
                    }
                    await Task.Delay(window - (now - _stamps.Peek()), cancellationToken);
                }
            }
            finally
            {
                _windowLock.Release();
            }
        }
        catch
        {
            _concurrency.Release();
            throw;
        }
        return new Releaser(_concurrency);
    }

    private sealed class Releaser(SemaphoreSlim semaphore) : IDisposable
    {
        private int _released;

        public void Dispose()
        {
            if (Interlocked.Exchange(ref _released, 1) == 0)
                semaphore.Release();
        }
    }
}
