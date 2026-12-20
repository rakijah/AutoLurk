using System.Text.Json;
using System.Text.Json.Nodes;
using AutoLurk.Core.Twitch;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Models;

public sealed class LiveStream
{
    private Uri? _streamUrl;

    private LiveStream(Channel channel, long broadcastId, JsonNode? game, int viewers, string title)
    {
        Channel = channel;
        BroadcastId = broadcastId;
        Game = game is JsonObject ? new Game(game) : null;
        Viewers = viewers;
        Title = title;
        DropsEnabled = !channel.Miner.Settings.AvailableDropsCheck;
    }

    public Channel Channel { get; }
    public long BroadcastId { get; }
    public Game? Game { get; }
    public int Viewers { get; set; }
    public string Title { get; }
    public bool DropsEnabled { get; set; }

    public static LiveStream FromGetStream(Channel channel, JsonNode channelData)
    {
        var stream = channelData["stream"];
        var settings = channelData["broadcastSettings"];
        return new LiveStream(channel, stream.Long("id"), settings?["game"], stream.Int("viewersCount"), settings.Str("title"));
    }

    public static LiveStream FromDirectory(Channel channel, JsonNode data, bool dropsEnabled) =>
        new(channel, data.Long("id"), data["game"], data.Int("viewersCount"), data.Str("title"))
        {
            DropsEnabled = dropsEnabled,
        };

    public async Task<Uri?> GetStreamUrlAsync(CancellationToken cancellationToken)
    {
        if (_streamUrl is not null)
            return _streamUrl;
        var twitch = Channel.Miner.Twitch;
        var tokenResponse = await twitch.GqlAsync(
            GqlQueries.PlaybackAccessToken.WithVariables(new JsonObject { ["login"] = Channel.Login }),
            cancellationToken);
        var tokenData = tokenResponse["data"]?["streamPlaybackAccessToken"];
        var value = Uri.EscapeDataString(tokenData.Str("value"));
        var signature = Uri.EscapeDataString(tokenData.Str("signature"));
        var playlistUri = new Uri($"https://usher.ttvnw.net/api/channel/hls/{Channel.Login}.m3u8?sig={signature}&token={value}");
        using var response = await twitch.GetAsync(playlistUri, cancellationToken);
        var qualities = await response.Content.ReadAsStringAsync(cancellationToken);
        if (TryParseError(qualities, out var error))
        {
            Channel.Miner.Log($"Stream URL get error: \"{error}\"");
            Channel.SetOffline();
            return null;
        }
        var lastLine = qualities.Trim().Split('\n')[^1].Trim();
        if (!Uri.TryCreate(lastLine, UriKind.Absolute, out var url))
            return null;
        return _streamUrl = url;
    }

    internal static bool TryParseError(string text, out string? error)
    {
        error = null;
        if (text.AsSpan().TrimStart() is not ['{' or '[', ..])
            return false;
        try
        {
            var json = JsonNode.Parse(text);
            if (json is JsonArray array)
                json = array.FirstOrDefault();
            error = json?["error"]?.ToString();
            return true;
        }
        catch (JsonException)
        {
            return false;
        }
    }
}
