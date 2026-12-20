using System.Net;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using AutoLurk.Core.Mining;
using AutoLurk.Core.Twitch;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Models;

public sealed partial class Channel : IEquatable<Channel>
{
    private static readonly TimeSpan OnlineDelay = TimeSpan.FromSeconds(120);
    private static readonly TimeSpan MinuteWatchedInterval = TimeSpan.FromSeconds(59);

    private LiveStream? _stream;
    private CancellationTokenSource? _pendingStreamUp;
    private string? _displayName;
    private DateTimeOffset _lastMinuteWatched;

    private Channel(Miner miner, long id, string login, string? displayName, bool aclBased)
    {
        Miner = miner;
        Id = id;
        Login = login;
        _displayName = displayName;
        AclBased = aclBased;
    }

    internal Miner Miner { get; }
    public long Id { get; }
    public string Login { get; }
    public bool AclBased { get; }

    public bool IsWatching { get; set; }

    public string Name => _displayName ?? Login;
    public Uri Url => new(Miner.Twitch.Client.ClientUrl, Login);
    public bool Online => _stream is not null;
    public bool Offline => _stream is null && _pendingStreamUp is null;
    public bool PendingOnline => _stream is null && _pendingStreamUp is not null;
    public Game? Game => _stream?.Game;
    public int? Viewers => _stream?.Viewers;
    public bool DropsEnabled => _stream?.DropsEnabled ?? false;
    public long? BroadcastId => _stream?.BroadcastId;

    internal static Channel FromAcl(Miner miner, JsonNode data) =>
        new(miner, data.Long("id"), data.Str("name"), data.StrOrNull("displayName"), aclBased: true);

    internal static Channel FromUser(Miner miner, long id, string login, string? displayName) =>
        new(miner, id, login, displayName, aclBased: false);

    internal static Channel FromDirectory(Miner miner, JsonNode data, bool dropsEnabled)
    {
        var broadcaster = data["broadcaster"];
        miner.SetAvatar(broadcaster.Str("login"), broadcaster.StrOrNull("profileImageURL"));
        var channel = new Channel(
            miner, broadcaster.Long("id"), broadcaster.Str("login"), broadcaster.StrOrNull("displayName"), aclBased: false);
        channel._stream = LiveStream.FromDirectory(channel, data, dropsEnabled);
        return channel;
    }

    internal GqlOperation StreamGql => GqlQueries.GetStreamInfo.WithVariables(new JsonObject { ["channel"] = Login });

    internal void SetViewers(int viewers)
    {
        if (_stream is not null)
            _stream.Viewers = viewers;
    }

    internal void Remove()
    {
        _pendingStreamUp?.Cancel();
        _pendingStreamUp = null;
    }

    public bool StatusChecked { get; private set; }

    internal void ApplyStatus(JsonNode? channelData)
    {
        if (channelData is null)
            _stream = null;
        else
        {
            Miner.SetAvatar(Login, channelData.StrOrNull("profileImageURL"));
            ExternalUpdate(channelData, []);
        }
        StatusChecked = true;
    }

    internal void ExternalUpdate(JsonNode channelData, IReadOnlyList<JsonNode> availableDrops)
    {
        if (channelData["stream"] is not JsonObject)
        {
            _stream = null;
            return;
        }
        var stream = LiveStream.FromGetStream(this, channelData);
        if (!stream.DropsEnabled)
            stream.DropsEnabled = CheckDropsEnabled(availableDrops);
        _stream = stream;
    }

    private bool CheckDropsEnabled(IEnumerable<JsonNode> availableDrops) =>
        availableDrops.Any(data =>
            Miner.Campaigns.TryGetValue(data.Str("id"), out var campaign)
            && campaign.CanEarn(this, ignoreChannelStatus: true));

    private async Task<LiveStream?> GetStreamAsync(CancellationToken cancellationToken)
    {
        JsonObject response;
        try
        {
            response = (await Miner.Twitch.AnonymousGqlAsync([StreamGql], cancellationToken)).FirstOrDefault()
                ?? throw new GqlException("Empty response");
        }
        catch (Exception ex) when (ex is MinerException or HttpRequestException)
        {
            throw new MinerException($"Channel: {Login}", ex);
        }
        var channelData = response["data"]?["user"];
        if (channelData is not JsonObject)
            return null;
        _displayName ??= channelData.StrOrNull("displayName");
        if (channelData["stream"] is not JsonObject)
            return null;
        var stream = LiveStream.FromGetStream(this, channelData);
        if (!stream.DropsEnabled)
        {
            try
            {
                var available = (await Miner.Twitch.AnonymousGqlAsync(
                    [GqlQueries.AvailableDrops.WithVariables(new JsonObject { ["channelID"] = Id.ToString() })],
                    cancellationToken)).FirstOrDefault();
                stream.DropsEnabled = CheckDropsEnabled(
                    available?["data"]?["channel"]?["viewerDropCampaigns"].Objects() ?? []);
            }
            catch (Exception ex) when (ex is MinerException or HttpRequestException)
            {
                Miner.Log($"AvailableDrops GQL call failed for channel: {Login}");
            }
        }
        return stream;
    }

    private async Task UpdateStreamAsync(CancellationToken cancellationToken)
    {
        var oldStream = _stream;
        _stream = await GetStreamAsync(cancellationToken);
        Miner.OnChannelUpdate(this, oldStream, _stream);
    }

    public void CheckOnline()
    {
        if (_pendingStreamUp is not null)
            return;
        var cts = CancellationTokenSource.CreateLinkedTokenSource(Miner.Token);
        _pendingStreamUp = cts;
        Miner.Run(async () =>
        {
            try
            {
                await Task.Delay(OnlineDelay, cts.Token);
                if (_pendingStreamUp == cts)
                    _pendingStreamUp = null;
                await UpdateStreamAsync(cts.Token);
            }
            finally
            {
                cts.Dispose();
            }
        });
    }

    public void SetOffline()
    {
        _pendingStreamUp?.Cancel();
        _pendingStreamUp = null;
        if (Online)
        {
            var oldStream = _stream;
            _stream = null;
            Miner.OnChannelUpdate(this, oldStream, null);
        }
    }

    internal async Task<bool> SendWatchAsync(CancellationToken cancellationToken)
    {
        if (_stream is null)
            return false;
        var streamUrl = await _stream.GetStreamUrlAsync(cancellationToken);
        if (streamUrl is null)
            return false;
        string chunks;
        using (var response = await Miner.Twitch.SendAsync(() =>
        {
            var request = new HttpRequestMessage(HttpMethod.Get, streamUrl);
            request.Headers.ConnectionClose = true;
            return request;
        }, cancellationToken))
        {
            if ((int)response.StatusCode >= 400)
                return false;
            chunks = await response.Content.ReadAsStringAsync(cancellationToken);
        }
        chunks = UrlKeyRegex().Replace(chunks, "");
        if (LiveStream.TryParseError(chunks, out var error))
        {
            if (error is not null)
                Miner.Log($"Send watch error: \"{error}\"");
            return false;
        }
        var chunkUrls = chunks.Trim().Split('\n')
            .Select(line => line.Trim())
            .Where(line => line.StartsWith("http", StringComparison.Ordinal))
            .ToList();
        foreach (var chunkUrl in chunkUrls)
        {
            using var head = await Miner.Twitch.SendAsync(
                () => new HttpRequestMessage(HttpMethod.Head, chunkUrl), cancellationToken);
            if (head.StatusCode != HttpStatusCode.OK)
                return false;
        }
        await SendMinuteWatchedAsync(cancellationToken);
        return true;
    }

    private async Task SendMinuteWatchedAsync(CancellationToken cancellationToken)
    {
        if (_stream is not { } stream || DateTimeOffset.UtcNow - _lastMinuteWatched < MinuteWatchedInterval)
            return;
        try
        {
            var sent = await Miner.Twitch.Spade.SendMinuteWatchedAsync(Id, Login, stream.BroadcastId, cancellationToken);
            if (sent)
                _lastMinuteWatched = DateTimeOffset.UtcNow;
            else
                Miner.Log($"Minute-watched rejected for channel: {Login}");
        }
        catch (Exception ex) when (ex is MinerException or HttpRequestException
            || (ex is OperationCanceledException && !cancellationToken.IsCancellationRequested))
        {
            Miner.Log($"Minute-watched failed for channel {Login}: {ex.Message}");
        }
    }

    public bool Equals(Channel? other) => other is not null && Id == other.Id;

    public override bool Equals(object? obj) => obj is Channel other && Equals(other);

    public override int GetHashCode() => Id.GetHashCode();

    public override string ToString() => Name;

    [GeneratedRegex("\"url\": ?\".+}\",")]
    private static partial Regex UrlKeyRegex();
}
