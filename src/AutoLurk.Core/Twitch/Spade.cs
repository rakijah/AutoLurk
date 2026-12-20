using System.Net;
using System.Text;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;

namespace AutoLurk.Core.Twitch;

/// <summary>Sends the player's "minute-watched" events, which earn channel points.</summary>
internal sealed partial class Spade(TwitchClient twitch)
{
    private static readonly SemaphoreSlim UrlGate = new(1, 1);
    private static Uri? _url;

    public async Task<bool> SendMinuteWatchedAsync(long channelId, string login, long broadcastId, CancellationToken ct)
    {
        var url = await GetUrlAsync(login, ct);
        var payload = new JsonArray(new JsonObject
        {
            ["event"] = "minute-watched",
            ["properties"] = new JsonObject
            {
                ["channel_id"] = channelId.ToString(),
                ["broadcast_id"] = broadcastId.ToString(),
                ["player"] = "site",
                ["user_id"] = twitch.Auth.UserId,
                ["live"] = true,
                ["channel"] = login,
            },
        });
        var data = Convert.ToBase64String(Encoding.UTF8.GetBytes(payload.ToJsonString()));
        var status = await twitch.WebPostFormAsync(url, [new("data", data)], ct);
        if (status == HttpStatusCode.NoContent)
            return true;
        Interlocked.CompareExchange(ref _url, null, url);
        return false;
    }

    /// <summary>The URL is the same for every account and channel, so all accounts share it.</summary>
    private async Task<Uri> GetUrlAsync(string login, CancellationToken ct)
    {
        if (Volatile.Read(ref _url) is { } cached)
            return cached;
        await UrlGate.WaitAsync(ct);
        try
        {
            return _url ??= await FetchUrlAsync(login, ct);
        }
        finally
        {
            UrlGate.Release();
        }
    }

    private async Task<Uri> FetchUrlAsync(string login, CancellationToken ct)
    {
        var settings = await twitch.WebFindAsync(new Uri($"https://www.twitch.tv/{login}"), SettingsRegex(), ct)
            ?? throw new MinerException("Twitch settings script not found");
        var spade = await twitch.WebFindAsync(new Uri(settings.Value), SpadeRegex(), ct);
        return spade is not null && Uri.TryCreate(spade.Groups[1].Value, UriKind.Absolute, out var url)
            ? url
            : throw new MinerException("Twitch spade URL not found");
    }

    [GeneratedRegex(@"https://(?:static\.twitchcdn\.net|assets\.twitch\.tv)/config/settings\.[^""']*?\.js")]
    private static partial Regex SettingsRegex();

    [GeneratedRegex("\"spade_url\":\"(.*?)\"")]
    private static partial Regex SpadeRegex();
}
