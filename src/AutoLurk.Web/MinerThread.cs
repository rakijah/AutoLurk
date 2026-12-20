using System.Collections.Concurrent;

namespace AutoLurk.Web;

/// <summary>Runs all miner code on one thread, because AutoLurk.Core is not thread-safe.</summary>
public sealed class MinerThread : SynchronizationContext, IDisposable
{
    private readonly BlockingCollection<(SendOrPostCallback Callback, object? State)> _queue = [];
    private readonly Thread _thread;

    public MinerThread()
    {
        _thread = new Thread(Run) { IsBackground = true, Name = "Miner" };
        _thread.Start();
    }

    /// <summary>Number of callbacks run so far, not counting reads queued with <see cref="ReadAsync"/>.</summary>
    public long Work { get; private set; }

    public override SynchronizationContext CreateCopy() => this;

    public override void Post(SendOrPostCallback callback, object? state) => TryPost(callback, state);

    private bool TryPost(SendOrPostCallback callback, object? state)
    {
        try
        {
            _queue.Add((callback, state));
            return true;
        }
        catch (InvalidOperationException)
        {
            return false;
        }
    }

    /// <summary>Ends the thread once queued work is done. Later work is rejected.</summary>
    public void Dispose() => _queue.CompleteAdding();

    public override void Send(SendOrPostCallback callback, object? state)
    {
        if (Thread.CurrentThread == _thread)
            callback(state);
        else
            InvokeAsync(() => callback(state)).GetAwaiter().GetResult();
    }

    public Task InvokeAsync(Action action) => InvokeAsync(() =>
    {
        action();
        return true;
    });

    public Task<T> InvokeAsync<T>(Func<T> action)
    {
        var result = new TaskCompletionSource<T>(TaskCreationOptions.RunContinuationsAsynchronously);
        var posted = TryPost(_ =>
        {
            try
            {
                result.SetResult(action());
            }
            catch (Exception ex)
            {
                result.SetException(ex);
            }
        }, null);
        if (!posted)
            result.SetException(new ObjectDisposedException(nameof(MinerThread)));
        return result.Task;
    }

    /// <summary>Runs <paramref name="read"/> without counting it as <see cref="Work"/>.</summary>
    public Task<T> ReadAsync<T>(Func<T> read) => InvokeAsync(() =>
    {
        Work--;
        return read();
    });

    private void Run()
    {
        SetSynchronizationContext(this);
        foreach (var (callback, state) in _queue.GetConsumingEnumerable())
        {
            Work++;
            callback(state);
        }
    }
}
