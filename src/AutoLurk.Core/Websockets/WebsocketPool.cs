using AutoLurk.Core.Twitch;

namespace AutoLurk.Core.Websockets;

public sealed class WebsocketPool(
    List<Websocket> websockets,
    AuthState auth,
    ClientInfo client,
    Action<Func<Task>> run,
    Action<Exception> reportError)
{
    public const int MaxWebsockets = 8;

    private bool _running;

    public List<Websocket> Websockets { get; } = websockets;

    internal AuthState Auth { get; } = auth;
    internal ClientInfo Client { get; } = client;

    internal void Run(Func<Task> work) => run(work);

    internal void ReportError(Exception exception) => reportError(exception);

    public async Task StartAsync(CancellationToken cancellationToken)
    {
        _running = true;
        await Task.WhenAll(Websockets.Select(ws => ws.StartAsync(cancellationToken)));
    }

    public async Task StopAsync(bool clearTopics)
    {
        _running = false;
        await Task.WhenAll(Websockets.Select(ws => ws.StopAsync()));
        if (clearTopics)
            Websockets.Clear();
    }

    public void AddTopics(IEnumerable<WebsocketTopic> topics)
    {
        var pending = topics.ToHashSet();
        foreach (var ws in Websockets)
            pending.ExceptWith(ws.Topics.Values);
        for (var index = 0; index < MaxWebsockets && pending.Count > 0; index++)
        {
            Websocket ws;
            if (index < Websockets.Count)
            {
                ws = Websockets[index];
            }
            else
            {
                ws = new Websocket(this, index);
                if (_running)
                    ws.StartNoWait();
                Websockets.Add(ws);
            }
            ws.AddTopics(pending);
        }
        if (pending.Count > 0)
            throw new MinerException("Maximum topics limit has been reached");
    }

    public void RemoveTopics(IEnumerable<string> topics)
    {
        var pending = topics.ToHashSet();
        if (pending.Count == 0)
            return;
        foreach (var ws in Websockets)
            ws.RemoveTopics(pending);
        var recycled = new List<WebsocketTopic>();
        while (Websockets.Count > 0
            && Websockets.Sum(ws => ws.Topics.Count) <= (Websockets.Count - 1) * Websocket.TopicsLimit)
        {
            var ws = Websockets[^1];
            Websockets.RemoveAt(Websockets.Count - 1);
            recycled.AddRange(ws.Topics.Values);
            _ = ws.StopAsync();
        }
        if (recycled.Count > 0)
            AddTopics(recycled);
    }
}
