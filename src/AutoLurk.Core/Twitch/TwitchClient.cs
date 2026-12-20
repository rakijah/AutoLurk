using System.Net;
using System.Security.Authentication;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.Json.Serialization.Metadata;
using System.Text.RegularExpressions;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Twitch;

public sealed class TwitchClient : IDisposable
{
    public static readonly TimeSpan RequestTimeout = TimeSpan.FromSeconds(10);
    private static readonly Uri GqlUri = new("https://gql.twitch.tv/gql");
    private static readonly string[] RetryErrors = ["service error", "PersistedQueryNotFound"];
    private static readonly string[] TimeoutErrors =
        ["service timeout", "request cancelled", "service unavailable", "context deadline exceeded"];

    private const int MaxEmptyRetries = 5;
    private readonly HttpClient _http;
    private readonly RateLimiter _gqlLimiter = new(5, TimeSpan.FromSeconds(1));
    private readonly Action<string> _print;
    private readonly HttpClient _anonymousHttp;
    private Spade? _spade;

    public TwitchClient(ClientInfo client, LoginInfo login, SessionStore sessionStore, Action<string> print)
    {
        Client = client;
        _print = print;
        var handler = new SocketsHttpHandler
        {
            CookieContainer = Cookies,
            UseCookies = true,
            AutomaticDecompression = DecompressionMethods.All,
            ConnectTimeout = TimeSpan.FromSeconds(5),
            MaxConnectionsPerServer = 50,
            PooledConnectionLifetime = TimeSpan.FromMinutes(5),
        };
        _http = new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan };
        _http.DefaultRequestHeaders.TryAddWithoutValidation("User-Agent", client.UserAgent);
        _anonymousHttp = new HttpClient(new SocketsHttpHandler
        {
            UseCookies = false,
            AutomaticDecompression = DecompressionMethods.All,
            ConnectTimeout = TimeSpan.FromSeconds(5),
            PooledConnectionLifetime = TimeSpan.FromMinutes(5),
        }) { Timeout = RequestTimeout };
        _anonymousHttp.DefaultRequestHeaders.TryAddWithoutValidation("User-Agent", ClientTypes.Web.UserAgent);
        _anonymousHttp.DefaultRequestHeaders.TryAddWithoutValidation("Client-Id", ClientTypes.Web.ClientId);
        Auth = new AuthState(this, login, sessionStore, print);
    }

    public ClientInfo Client { get; }
    public CookieContainer Cookies { get; } = new();
    public AuthState Auth { get; }
    internal Spade Spade => _spade ??= new Spade(this);

    public async Task<HttpResponseMessage> SendAsync(
        Func<HttpRequestMessage> requestFactory,
        CancellationToken cancellationToken,
        DateTimeOffset? invalidateAfter = null,
        HttpCompletionOption completion = HttpCompletionOption.ResponseContentRead)
    {
        var backoff = new ExponentialBackoff(3 * 60);
        while (true)
        {
            var delay = backoff.Next();
            cancellationToken.ThrowIfCancellationRequested();
            if (invalidateAfter is { } deadline && DateTimeOffset.UtcNow >= deadline - RequestTimeout)
                throw new RequestInvalidException();
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
            timeout.CancelAfter(RequestTimeout);
            HttpResponseMessage? response = null;
            try
            {
                using var request = requestFactory();
                response = await _http.SendAsync(request, completion, timeout.Token);
                if ((int)response.StatusCode < 500)
                    return response;
                response.Dispose();
                _print($"Twitch is down, retrying in {Math.Round(delay.TotalSeconds)} seconds...");
            }
            catch (HttpRequestException ex) when (ex.InnerException is AuthenticationException)
            {
                throw;
            }
            catch (Exception ex) when (
                ex is HttpRequestException or OperationCanceledException or IOException
                && !cancellationToken.IsCancellationRequested)
            {
                response?.Dispose();
                if (backoff.Steps > 1)
                {
                    var url = requestFactory().RequestUri;
                    _print($"Cannot connect to Twitch, retrying in {Math.Round(delay.TotalSeconds)} seconds... ({url})");
                }
            }
            await Task.Delay(delay, cancellationToken);
        }
    }

    /// <summary>Reads a page as the web site requests it, without the login, until <paramref name="regex"/> matches.</summary>
    public async Task<Match?> WebFindAsync(Uri uri, Regex regex, CancellationToken cancellationToken)
    {
        const int Overlap = 1024;
        using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
        timeout.CancelAfter(RequestTimeout);
        using var response = await _anonymousHttp.GetAsync(uri, HttpCompletionOption.ResponseHeadersRead, timeout.Token);
        response.EnsureSuccessStatusCode();
        await using var stream = await response.Content.ReadAsStreamAsync(timeout.Token);
        using var reader = new StreamReader(stream);
        var buffer = new char[16384];
        var text = "";
        int read;
        while ((read = await reader.ReadAsync(buffer, timeout.Token)) > 0)
        {
            text = string.Concat(text.AsSpan(Math.Max(0, text.Length - Overlap)), buffer.AsSpan(0, read));
            if (regex.Match(text) is { Success: true } match)
                return match;
        }
        return null;
    }

    public async Task<HttpStatusCode> WebPostFormAsync(
        Uri uri, IEnumerable<KeyValuePair<string, string>> form, CancellationToken cancellationToken)
    {
        using var content = new FormUrlEncodedContent(form);
        using var response = await _anonymousHttp.PostAsync(uri, content, cancellationToken);
        return response.StatusCode;
    }

    public Task<HttpResponseMessage> GetAsync(Uri uri, CancellationToken cancellationToken) =>
        SendAsync(() => new HttpRequestMessage(HttpMethod.Get, uri), cancellationToken);

    public async Task<JsonObject> GqlAsync(GqlOperation operation, CancellationToken cancellationToken) =>
        (JsonObject)await GqlRawAsync(operation.ToJson(), cancellationToken);

    public async Task<List<JsonObject>> AnonymousGqlAsync(IReadOnlyList<GqlOperation> operations, CancellationToken cancellationToken)
    {
        if (operations.Count == 0)
            return [];
        var payload = new JsonArray(operations.Select(o => (JsonNode)o.ToJson()).ToArray());
        using (await _gqlLimiter.AcquireAsync(cancellationToken))
        {
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
            timeout.CancelAfter(RequestTimeout);
            using var request = new HttpRequestMessage(HttpMethod.Post, GqlUri)
            {
                Content = new StringContent(payload.ToJsonString(), Encoding.UTF8, "application/json"),
            };
            using var response = await _anonymousHttp.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, timeout.Token);
            if (!response.IsSuccessStatusCode)
                throw new GqlException($"Anonymous GQL request failed ({(int)response.StatusCode})");
            try
            {
                return await ParseAsync(response, timeout.Token) is JsonArray array ? array.OfType<JsonObject>().ToList() : [];
            }
            catch (JsonException)
            {
                throw new GqlException("Invalid anonymous GQL response");
            }
            catch (IOException ex)
            {
                throw new HttpRequestException(ex.Message, ex);
            }
        }
    }

    public async Task<List<JsonObject>> GqlAsync(IReadOnlyList<GqlOperation> operations, CancellationToken cancellationToken)
    {
        if (operations.Count == 0)
            return [];
        var payload = new JsonArray(operations.Select(o => (JsonNode)o.ToJson()).ToArray());
        var response = await GqlRawAsync(payload, cancellationToken);
        return response is JsonArray array ? array.OfType<JsonObject>().ToList() : [(JsonObject)response];
    }

    /// <summary>Reads only the fields of <typeparamref name="T"/> from the response, without keeping the whole response in memory.</summary>
    internal async Task<List<T>> GqlAsync<T>(
        IReadOnlyList<GqlOperation> operations, JsonTypeInfo<List<GqlResponse<T>>> typeInfo, CancellationToken cancellationToken)
        where T : class
    {
        if (operations.Count == 0)
            return [];
        var body = new JsonArray(operations.Select(o => (JsonNode)o.ToJson()).ToArray()).ToJsonString();
        var backoff = new ExponentialBackoff(60);
        var singleRetry = true;
        while (true)
        {
            var delay = backoff.Next();
            List<GqlResponse<T>>? responses = null;
            using (await _gqlLimiter.AcquireAsync(cancellationToken))
            {
                await Auth.ValidateAsync(cancellationToken);
                using var response = await SendAsync(() => GqlRequest(body), cancellationToken, completion: HttpCompletionOption.ResponseHeadersRead);
                if (response.StatusCode == HttpStatusCode.Unauthorized)
                {
                    Auth.Expire("Login rejected by Twitch");
                    continue;
                }
                using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
                timeout.CancelAfter(RequestTimeout);
                try
                {
                    await using var stream = await response.Content.ReadAsStreamAsync(timeout.Token);
                    responses = await JsonSerializer.DeserializeAsync(stream, typeInfo, timeout.Token)
                        ?? throw new GqlException("Empty GQL response");
                }
                catch (JsonException)
                {
                    throw new GqlException($"Invalid GQL response ({(int)response.StatusCode})");
                }
                catch (Exception ex) when (
                    ex is HttpRequestException or OperationCanceledException or IOException
                    && !cancellationToken.IsCancellationRequested)
                {
                    if (backoff.Steps > 1)
                        _print($"Cannot read Twitch response, retrying in {Math.Round(delay.TotalSeconds)} seconds...");
                }
            }
            if (responses is null)
            {
                await Task.Delay(delay, cancellationToken);
                continue;
            }

            var retry = false;
            foreach (var item in responses)
            {
                if (item.Errors is { Count: > 0 } errors)
                {
                    var handled = false;
                    foreach (var message in errors.Select(e => e.Message).OfType<string>())
                    {
                        if (singleRetry && RetryErrors.Contains(message))
                        {
                            singleRetry = false;
                            if (delay < TimeSpan.FromSeconds(5))
                                delay = TimeSpan.FromSeconds(5);
                            retry = handled = true;
                            break;
                        }
                        if (message == "server error")
                        {
                            handled = true;
                            break;
                        }
                        if (TimeoutErrors.Contains(message))
                        {
                            retry = handled = true;
                            break;
                        }
                    }
                    if (!handled)
                        throw new GqlException(string.Join("; ", errors.Select(e => e.Message)));
                }
                else if (item.Error is { } error)
                {
                    throw new GqlException($"{error}: {item.Message}");
                }
                if (retry)
                    break;
            }
            if (!retry)
                return responses.Select(r => r.Data).OfType<T>().ToList();
            await Task.Delay(delay, cancellationToken);
        }
    }

    private HttpRequestMessage GqlRequest(string body)
    {
        var request = new HttpRequestMessage(HttpMethod.Post, GqlUri)
        {
            Content = new StringContent(body, Encoding.UTF8, "application/json"),
        };
        Auth.ApplyHeaders(request, gql: true);
        return request;
    }

    private async Task<JsonNode> GqlRawAsync(JsonNode payload, CancellationToken cancellationToken)
    {
        var body = payload.ToJsonString();
        var backoff = new ExponentialBackoff(60);
        var singleRetry = true;
        var emptyRetries = 0;
        while (true)
        {
            var delay = backoff.Next();
            JsonNode? responseJson = null;
            using (await _gqlLimiter.AcquireAsync(cancellationToken))
            {
                await Auth.ValidateAsync(cancellationToken);
                using var response = await SendAsync(() => GqlRequest(body), cancellationToken, completion: HttpCompletionOption.ResponseHeadersRead);
                if (response.StatusCode == HttpStatusCode.Unauthorized)
                {
                    Auth.Expire("Login rejected by Twitch");
                    continue;
                }
                using var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
                timeout.CancelAfter(RequestTimeout);
                try
                {
                    responseJson = await ParseAsync(response, timeout.Token) ?? throw new GqlException("Empty GQL response");
                }
                catch (JsonException)
                {
                    throw new GqlException($"Invalid GQL response ({(int)response.StatusCode})");
                }
                catch (Exception ex) when (
                    ex is HttpRequestException or OperationCanceledException or IOException
                    && !cancellationToken.IsCancellationRequested)
                {
                    if (backoff.Steps > 1)
                        _print($"Cannot read Twitch response, retrying in {Math.Round(delay.TotalSeconds)} seconds...");
                }
            }
            if (responseJson is null)
            {
                await Task.Delay(delay, cancellationToken);
                continue;
            }

            var forceRetry = false;
            IEnumerable<JsonNode?> responses = responseJson is JsonArray list ? list : [responseJson];
            foreach (var item in responses.OfType<JsonObject>())
            {
                if (item["errors"] is JsonArray { Count: > 0 } errors)
                {
                    var handled = false;
                    foreach (var error in errors.OfType<JsonObject>())
                    {
                        var message = error.StrOrNull("message");
                        if (message is null)
                            continue;
                        if (singleRetry && RetryErrors.Contains(message))
                        {
                            singleRetry = false;
                            if (delay < TimeSpan.FromSeconds(5))
                                delay = TimeSpan.FromSeconds(5);
                            forceRetry = handled = true;
                            break;
                        }
                        if (message == "server error")
                        {
                            NullifyPath(item["data"], error["path"] as JsonArray);
                            handled = true;
                            break;
                        }
                        if (TimeoutErrors.Contains(message))
                        {
                            forceRetry = handled = true;
                            break;
                        }
                    }
                    if (!handled)
                        throw new GqlException(errors.ToJsonString());
                }
                else if (item["error"] is not null)
                {
                    throw new GqlException($"{item["error"]}: {item["message"]}");
                }
                else if (item["data"] is JsonObject { Count: 0 })
                {
                    if (++emptyRetries > MaxEmptyRetries)
                        throw new GqlException("Empty GQL response data");
                    System.Diagnostics.Debug.WriteLine($"{DateTime.Now:HH:mm:ss.fff} Empty GQL data, retry {emptyRetries} in {delay.TotalSeconds:0.0}s");
                    forceRetry = true;
                }
                if (forceRetry)
                    break;
            }
            if (!forceRetry)
                return responseJson;
            await Task.Delay(delay, cancellationToken);
        }
    }

    private static async Task<JsonNode?> ParseAsync(HttpResponseMessage response, CancellationToken cancellationToken)
    {
        await using var stream = await response.Content.ReadAsStreamAsync(cancellationToken);
        return await JsonNode.ParseAsync(stream, cancellationToken: cancellationToken);
    }

    private static void NullifyPath(JsonNode? data, JsonArray? path)
    {
        if (data is null || path is null || path.Count == 0)
            return;
        var node = data;
        for (var i = 0; i < path.Count - 1 && node is not null; i++)
            node = Index(node, path[i]);
        switch (node, path[^1])
        {
            case (JsonObject obj, JsonValue key) when key.TryGetValue<string>(out var name):
                obj[name] = null;
                break;
            case (JsonArray arr, JsonValue key) when key.TryGetValue<int>(out var index) && index < arr.Count:
                arr[index] = null;
                break;
        }
    }

    private static JsonNode? Index(JsonNode node, JsonNode? key) => (node, key) switch
    {
        (JsonObject obj, JsonValue k) when k.TryGetValue<string>(out var name) => obj[name],
        (JsonArray arr, JsonValue k) when k.TryGetValue<int>(out var index) && index < arr.Count => arr[index],
        _ => null,
    };

    public static FormUrlEncodedContent Form(params (string Key, string Value)[] values) =>
        new(values.Select(v => new KeyValuePair<string, string>(v.Key, v.Value)));

    public void Dispose()
    {
        _http.Dispose();
        _anonymousHttp.Dispose();
    }
}
