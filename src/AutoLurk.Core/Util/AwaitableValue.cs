namespace AutoLurk.Core.Util;

public sealed class AwaitableValue<T> where T : class
{
    private readonly AsyncManualResetEvent _event = new();

    public T? Value { get; private set; }

    public async Task<T> GetAsync(CancellationToken cancellationToken)
    {
        while (true)
        {
            await _event.WaitAsync(cancellationToken);
            if (Value is { } value)
                return value;
        }
    }

    public void Set(T value)
    {
        Value = value;
        _event.Set();
    }

    public void Clear()
    {
        Value = null;
        _event.Reset();
    }
}
