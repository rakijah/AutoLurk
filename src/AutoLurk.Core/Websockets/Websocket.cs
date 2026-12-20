using System.Buffers;
using System.Net.WebSockets;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading.Channels;
using AutoLurk.Core.Twitch;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Websockets;

public sealed class WebsocketClosedException(bool received) : Exception("Websocket closed")
{
    public bool Received { get; } = received;
}

public sealed class Websocket
{
    public const int TopicsLimit = 50;
    private static readonly Uri PubSubUri = new("wss://pubsub-edge.twitch.tv/v1");
    private static readonly TimeSpan PingInterval = TimeSpan.FromMinutes(3);
    private static readonly TimeSpan PingTimeout = TimeSpan.FromSeconds(10);

    private readonly WebsocketPool _pool;
    private readonly HashSet<string> _submitted = [];
    private readonly AsyncManualResetEvent _connected = new();
    private readonly AsyncManualResetEvent _wake = new();
    private ClientWebSocket? _ws;
    private CancellationTokenSource? _cts;
    private Task? _task;
    private bool _topicsChanged;
    private bool _reconnectRequested;
    private DateTime _nextPing = DateTime.UtcNow;
    private DateTime _maxPong = DateTime.UtcNow + PingTimeout;

    internal Websocket(WebsocketPool pool, int index)
    {
        _pool = pool;
        Index = index;
    }

    public int Index { get; }

    public int Number => Index + 1;

    public string Status { get; private set; } = "Disconnected";

    public int TopicCount { get; private set; }

    internal Dictionary<string, WebsocketTopic> Topics { get; } = [];

    internal void StartNoWait()
    {
        if (_task is null || _task.IsCompleted)
        {
            _cts = new CancellationTokenSource();
            _task = RunAsync(_cts.Token);
        }
    }

    internal async Task StartAsync(CancellationToken cancellationToken)
    {
        StartNoWait();
        await _connected.WaitAsync(cancellationToken);
    }

    internal async Task StopAsync()
    {
        if (_cts is null)
            return;
        if (_ws is not null)
            Status = "Disconnecting...";
        await _cts.CancelAsync();
        if (_task is not null)
            await Task.WhenAny(_task, Task.Delay(TimeSpan.FromSeconds(2)));
        _cts.Dispose();
        _cts = null;
        _task = null;
        Status = "Disconnected";
    }

    internal void AddTopics(HashSet<WebsocketTopic> topics)
    {
        var changed = false;
        while (topics.Count > 0 && Topics.Count < TopicsLimit)
        {
            var topic = topics.First();
            topics.Remove(topic);
            Topics[topic.Id] = topic;
            changed = true;
        }
        if (changed)
            OnTopicsChanged();
    }

    internal void RemoveTopics(HashSet<string> topics)
    {
        var existing = topics.Where(Topics.ContainsKey).ToList();
        if (existing.Count == 0)
            return;
        foreach (var id in existing)
        {
            topics.Remove(id);
            Topics.Remove(id);
        }
        OnTopicsChanged();
    }

    private void OnTopicsChanged()
    {
        _topicsChanged = true;
        TopicCount = Topics.Count;
        _wake.Set();
    }

    private void RequestReconnect()
    {
        _nextPing = DateTime.UtcNow;
        _reconnectRequested = true;
        _wake.Set();
    }

    private async Task RunAsync(CancellationToken cancellationToken)
    {
        try
        {
            Status = "Initializing...";
            await _pool.Auth.WaitUntilLoggedInAsync(cancellationToken);
            Status = "Connecting...";
            var backoff = new ExponentialBackoff(3 * 60);
            while (!cancellationToken.IsCancellationRequested)
            {
                await _pool.Auth.WaitUntilLoggedInAsync(cancellationToken);
                using var ws = new ClientWebSocket();
                ws.Options.SetRequestHeader("User-Agent", _pool.Client.UserAgent);
                try
                {
                    using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
                    timeout.CancelAfter(TwitchClient.RequestTimeout);
                    await ws.ConnectAsync(PubSubUri, timeout.Token);
                }
                catch (Exception) when (!cancellationToken.IsCancellationRequested)
                {
                    await Task.Delay(backoff.Next(), cancellationToken);
                    continue;
                }
                backoff.Reset();
                await HandleConnectionAsync(ws, cancellationToken);
                if (!cancellationToken.IsCancellationRequested)
                    Status = "Reconnecting...";
            }
        }
        catch (OperationCanceledException) when (cancellationToken.IsCancellationRequested)
        {
        }
    }

    private async Task HandleConnectionAsync(ClientWebSocket ws, CancellationToken cancellationToken)
    {
        _ws = ws;
        _reconnectRequested = false;
        _connected.Set();
        Status = "Connected";
        var messages = Channel.CreateUnbounded<JsonObject>(new UnboundedChannelOptions { SingleReader = true });
        using var receiveCts = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
        var receiveTask = ReceiveLoopAsync(ws, messages.Writer, receiveCts.Token);
        try
        {
            while (!_reconnectRequested)
            {
                cancellationToken.ThrowIfCancellationRequested();
                _wake.Reset();
                await HandlePingAsync(ws, cancellationToken);
                await HandleTopicsAsync(ws, cancellationToken);
                await HandleReceiveAsync(messages.Reader, cancellationToken);
            }
        }
        catch (Exception ex) when (!cancellationToken.IsCancellationRequested)
        {
            _pool.ReportError(new MinerException($"Websocket[{Index}] disconnected", ex));
        }
        finally
        {
            _ws = null;
            _connected.Reset();
            _submitted.Clear();
            _topicsChanged = true;
            if (cancellationToken.IsCancellationRequested && ws.State == WebSocketState.Open)
            {
                using var closeTimeout = new CancellationTokenSource(TimeSpan.FromSeconds(1));
                try
                {
                    await ws.CloseAsync(WebSocketCloseStatus.NormalClosure, null, closeTimeout.Token);
                }
                catch (Exception)
                {
                }
            }
            await receiveCts.CancelAsync();
            ws.Abort();
            try
            {
                await receiveTask;
            }
            catch (Exception)
            {
            }
        }
    }

    private async Task HandlePingAsync(ClientWebSocket ws, CancellationToken cancellationToken)
    {
        var now = DateTime.UtcNow;
        if (now >= _nextPing)
        {
            _nextPing = now + PingInterval;
            _maxPong = now + PingTimeout;
            await SendAsync(ws, new JsonObject { ["type"] = "PING" }, cancellationToken);
        }
        else if (now >= _maxPong)
        {
            RequestReconnect();
        }
    }

    private async Task HandleTopicsAsync(ClientWebSocket ws, CancellationToken cancellationToken)
    {
        if (!_topicsChanged)
            return;
        _topicsChanged = false;
        var token = _pool.Auth.AccessToken;
        var removed = _submitted.Where(id => !Topics.ContainsKey(id)).ToList();
        foreach (var chunk in removed.Chunk(20))
            await SendAsync(ws, TopicsMessage("UNLISTEN", chunk, token), cancellationToken);
        _submitted.ExceptWith(removed);
        var added = Topics.Keys.Where(id => !_submitted.Contains(id)).ToList();
        foreach (var chunk in added.Chunk(20))
            await SendAsync(ws, TopicsMessage("LISTEN", chunk, token), cancellationToken);
        _submitted.UnionWith(added);
    }

    private static JsonObject TopicsMessage(string type, string[] topics, string? token) => new()
    {
        ["type"] = type,
        ["data"] = new JsonObject
        {
            ["topics"] = new JsonArray(topics.Select(t => (JsonNode)t).ToArray()),
            ["auth_token"] = token,
        },
    };

    /// <summary>Waits until messages arrive, topics change, a reconnect is requested or a ping is due.</summary>
    private async Task HandleReceiveAsync(ChannelReader<JsonObject> reader, CancellationToken cancellationToken)
    {
        var due = (_nextPing < _maxPong ? _nextPing : _maxPong) - DateTime.UtcNow;
        if (due <= TimeSpan.Zero)
            return;
        using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
        timeout.CancelAfter(due);
        try
        {
            var read = reader.WaitToReadAsync(timeout.Token).AsTask();
            if (await Task.WhenAny(read, _wake.WaitAsync()) != read)
            {
                await timeout.CancelAsync();
                return;
            }
            if (!await read)
            {
                await reader.Completion;
                throw new WebsocketClosedException(received: false);
            }
            while (reader.TryRead(out var message))
                HandleMessage(message);
        }
        catch (OperationCanceledException) when (!cancellationToken.IsCancellationRequested)
        {
        }
    }

    private void HandleMessage(JsonObject message)
    {
        switch (message.Str("type"))
        {
            case "MESSAGE":
                var data = message["data"];
                if (Topics.TryGetValue(data.Str("topic"), out var topic)
                    && JsonNode.Parse(data.Str("message")) is JsonObject payload)
                {
                    _pool.Run(() => topic.ProcessAsync(payload));
                }
                break;
            case "PONG":
                _maxPong = _nextPing;
                break;
            case "RECONNECT":
                RequestReconnect();
                break;
            case "RESPONSE" when message.Str("error") == "ERR_BADAUTH":
                _pool.Auth.Expire("Login rejected by Twitch");
                RequestReconnect();
                break;
        }
    }

    private static async Task SendAsync(ClientWebSocket ws, JsonObject message, CancellationToken cancellationToken)
    {
        if (message.Str("type") != "PING")
            message["nonce"] = Nonce.Create(Nonce.Ascii, 30);
        var bytes = Encoding.UTF8.GetBytes(message.ToJsonString());
        await ws.SendAsync(bytes, WebSocketMessageType.Text, true, cancellationToken);
    }

    private static async Task ReceiveLoopAsync(
        ClientWebSocket ws, ChannelWriter<JsonObject> writer, CancellationToken cancellationToken)
    {
        var buffer = new ArrayBufferWriter<byte>();
        try
        {
            while (true)
            {
                var memory = buffer.GetMemory(4096);
                var result = await ws.ReceiveAsync(memory, cancellationToken);
                if (result.MessageType == WebSocketMessageType.Close)
                {
                    writer.TryComplete(new WebsocketClosedException(received: true));
                    return;
                }
                buffer.Advance(result.Count);
                if (!result.EndOfMessage)
                    continue;
                if (result.MessageType == WebSocketMessageType.Text)
                {
                    try
                    {
                        if (JsonNode.Parse(buffer.WrittenSpan) is JsonObject message)
                            writer.TryWrite(message);
                    }
                    catch (JsonException)
                    {
                    }
                }
                buffer.ResetWrittenCount();
            }
        }
        catch (Exception ex)
        {
            writer.TryComplete(ex);
        }
    }
}
