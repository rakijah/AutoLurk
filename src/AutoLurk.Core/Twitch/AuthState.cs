using System.Net;
using System.Text.Json.Nodes;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Twitch;

public sealed class AuthState(TwitchClient client, LoginInfo login, SessionStore sessionStore, Action<string> print)
{
    private static readonly Uri ValidateUri = new("https://id.twitch.tv/oauth2/validate");
    private static readonly Uri AuthorizeUri = new("https://id.twitch.tv/oauth2/authorize");
    private static readonly Uri RevokeUri = new("https://id.twitch.tv/oauth2/revoke");

    private readonly SemaphoreSlim _lock = new(1, 1);
    private static readonly TimeSpan ExpiryMargin = TimeSpan.FromMinutes(5);
    private static readonly TimeSpan MaxTimerDelay = TimeSpan.FromDays(20);

    private readonly AsyncManualResetEvent _loggedIn = new();
    private CancellationTokenSource? _expiryTimer;
    private string? _expiredReason;

    public long UserId { get; private set; }
    public string? DeviceId { get; private set; }
    public string? SessionId { get; private set; }
    public string? AccessToken { get; private set; }
    public DateTimeOffset? ExpiresAt { get; private set; }

    public event EventHandler? Expired;

    public Task WaitUntilLoggedInAsync(CancellationToken cancellationToken) => _loggedIn.WaitAsync(cancellationToken);

    public async Task ValidateAsync(CancellationToken cancellationToken)
    {
        if (_loggedIn.IsSet && ExpiresAt is { } expiresAt && DateTimeOffset.UtcNow >= expiresAt - ExpiryMargin)
            Expire("Login expired");
        if (_loggedIn.IsSet)
            return;
        await _lock.WaitAsync(cancellationToken);
        try
        {
            if (!_loggedIn.IsSet)
                await ValidateCoreAsync(cancellationToken);
        }
        finally
        {
            _lock.Release();
        }
    }

    public void ApplyHeaders(HttpRequestMessage request, bool gql = false)
    {
        var headers = request.Headers;
        headers.TryAddWithoutValidation("Accept", "*/*");
        headers.TryAddWithoutValidation("Accept-Language", "en-US");
        headers.TryAddWithoutValidation("Pragma", "no-cache");
        headers.TryAddWithoutValidation("Cache-Control", "no-cache");
        headers.TryAddWithoutValidation("Client-Id", client.Client.ClientId);
        if (SessionId is not null)
            headers.TryAddWithoutValidation("Client-Session-Id", SessionId);
        if (DeviceId is not null)
            headers.TryAddWithoutValidation("X-Device-Id", DeviceId);
        if (gql)
        {
            var origin = client.Client.ClientUrl.GetLeftPart(UriPartial.Authority);
            headers.TryAddWithoutValidation("Origin", origin);
            headers.TryAddWithoutValidation("Referer", origin);
            headers.TryAddWithoutValidation("Authorization", $"OAuth {AccessToken}");
        }
    }

    public void Expire(string reason)
    {
        if (!_loggedIn.IsSet)
            return;
        print($"{reason}, please log in again.");
        var session = sessionStore.Load();
        session.AccessToken = null;
        sessionStore.Save(session);
        Invalidate(deleteSession: false);
        _expiredReason = reason;
        login.Update(reason, null);
        login.NotifyExpired(reason);
        Expired?.Invoke(this, EventArgs.Empty);
    }

    public void Invalidate(bool deleteSession)
    {
        _expiryTimer?.Cancel();
        _expiryTimer = null;
        AccessToken = null;
        UserId = 0;
        ExpiresAt = null;
        _loggedIn.Reset();
        if (deleteSession)
            sessionStore.Delete();
    }

    public async Task RevokeAsync(CancellationToken cancellationToken)
    {
        if (AccessToken is { } token)
            await RevokeTokenAsync(client.Client.ClientId, token, cancellationToken);
        Invalidate(deleteSession: true);
        login.Update("Logged out", null);
    }

    private async Task RevokeTokenAsync(string clientId, string token, CancellationToken cancellationToken)
    {
        using var response = await client.SendAsync(() => new HttpRequestMessage(HttpMethod.Post, RevokeUri)
        {
            Content = TwitchClient.Form(("client_id", clientId), ("token", token)),
        }, cancellationToken);
        if (response.StatusCode != HttpStatusCode.OK)
            print($"Failed to invalidate the auth token: {(int)response.StatusCode}");
    }

    private async Task ValidateCoreAsync(CancellationToken cancellationToken)
    {
        SessionId ??= Nonce.Create(Nonce.HexLower, 16);
        var session = sessionStore.Load();
        DeviceId ??= session.DeviceId ?? await FetchDeviceIdAsync(cancellationToken);
        client.Cookies.Add(new Cookie("unique_id", DeviceId, "/", ".twitch.tv"));
        session.DeviceId = DeviceId;

        login.Update("Logging in...", null);
        JsonObject? validated = null;
        for (var clientMismatchAttempt = 0; clientMismatchAttempt < 2 && validated is null; clientMismatchAttempt++)
        {
            for (var invalidTokenAttempt = 0; invalidTokenAttempt < 2; invalidTokenAttempt++)
            {
                session.AccessToken ??= await BrowserLoginAsync(cancellationToken);
                using var response = await client.SendAsync(() =>
                {
                    var request = new HttpRequestMessage(HttpMethod.Get, ValidateUri);
                    request.Headers.TryAddWithoutValidation("Authorization", $"OAuth {session.AccessToken}");
                    return request;
                }, cancellationToken);
                if (response.StatusCode == HttpStatusCode.Unauthorized)
                {
                    session.AccessToken = null;
                    continue;
                }
                if (response.StatusCode == HttpStatusCode.OK)
                {
                    validated = JsonNode.Parse(await response.Content.ReadAsStringAsync(cancellationToken)) as JsonObject;
                    break;
                }
            }
            if (validated is null)
                throw new MinerException("Login verification failure");
            if (validated.Str("client_id") != client.Client.ClientId)
            {
                await RevokeTokenAsync(validated.Str("client_id"), session.AccessToken!, cancellationToken);
                session.AccessToken = null;
                validated = null;
            }
        }
        if (validated is null)
            throw new MinerException("Login verification failure");

        AccessToken = session.AccessToken;
        UserId = validated.Long("user_id");
        var expiresIn = validated.Long("expires_in");
        ExpiresAt = expiresIn > 0 ? DateTimeOffset.UtcNow.AddSeconds(expiresIn) : null;
        sessionStore.Save(session);
        _expiredReason = null;
        login.Update("Logged in", UserId, validated.Str("login"), ExpiresAt);
        _loggedIn.Set();
        if (ExpiresAt is { } expiresAt)
            StartExpiryTimer(expiresAt);
    }

    private void StartExpiryTimer(DateTimeOffset expiresAt)
    {
        var timer = new CancellationTokenSource();
        _expiryTimer = timer;
        _ = RunAsync();

        async Task RunAsync()
        {
            try
            {
                TimeSpan remaining;
                while ((remaining = expiresAt - ExpiryMargin - DateTimeOffset.UtcNow) > TimeSpan.Zero)
                    await Task.Delay(remaining < MaxTimerDelay ? remaining : MaxTimerDelay, timer.Token);
                Expire("Login expired");
            }
            catch (OperationCanceledException)
            {
            }
        }
    }

    private async Task<string> FetchDeviceIdAsync(CancellationToken cancellationToken)
    {
        using var response = await client.SendAsync(() =>
        {
            var request = new HttpRequestMessage(HttpMethod.Get, client.Client.ClientUrl);
            ApplyHeaders(request);
            return request;
        }, cancellationToken);
        return client.Cookies.GetCookies(client.Client.ClientUrl)["unique_id"]?.Value
            ?? Nonce.Create(Nonce.HexLower, 32);
    }

    private async Task<string> BrowserLoginAsync(CancellationToken cancellationToken)
    {
        var state = Nonce.Create(Nonce.Ascii, 32);
        var query = TwitchClient.Form(
            ("client_id", client.Client.ClientId),
            ("redirect_uri", LoginInfo.RedirectUri.AbsoluteUri),
            ("response_type", "token"),
            ("state", state));
        var uri = new UriBuilder(AuthorizeUri) { Query = await query.ReadAsStringAsync(cancellationToken) }.Uri;
        print("Log in to Twitch to continue.");
        var token = await login.RequestLoginAsync(
            uri, state, _expiredReason ?? "Login required", cancellationToken);
        login.Update("Logging in...", null);
        return token;
    }
}
