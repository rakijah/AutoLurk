using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.Json.Serialization;

namespace AutoLurk.Web;

[JsonConverter(typeof(CamelCaseEnumConverter<AlertType>))]
public enum AlertType
{
    Login,
    Error,
    Stale,
    Outside,
    ClaimReward,
    LinkAccount,
    Claimed,
}

public sealed class CamelCaseEnumConverter<T>() : JsonStringEnumConverter<T>(JsonNamingPolicy.CamelCase, allowIntegerValues: false)
    where T : struct, Enum;

public sealed class AlertData
{
    public string Url { get; set; } = "";
    public string Token { get; set; } = "";
    public List<AlertType> Disabled { get; set; } = [];
    public bool HadLogin { get; set; }
    public List<string> Sent { get; set; } = [];
}

public sealed record Alert(string Title, string Message, string? Click = null, bool Urgent = false);

/// <param name="Key">Identifies the alert, so that it is sent only once.</param>
/// <param name="Permanent">False if the alert can be sent again after the condition has cleared.</param>
public sealed record AlertCondition(string Key, bool Permanent, AlertType Type, Alert Alert);

/// <param name="label">Prefixes alert titles, to tell accounts apart.</param>
public sealed class Alerts(string filePath, Func<string?> label, IHttpClientFactory httpFactory, ILogger<Alerts> logger)
{
    private const int MaxSent = 500;
    private const int MaxPendingClaims = 50;

    private readonly Lock _lock = new();
    private readonly AlertData _data = JsonFile.Load(filePath, JsonFile.Types.AlertData);
    private readonly Queue<Alert> _claims = new();

    public AlertSettingsDto Settings
    {
        get
        {
            lock (_lock)
                return new AlertSettingsDto(_data.Url, _data.Token.Length > 0, [.. _data.Disabled]);
        }
    }

    public bool HadLogin
    {
        get
        {
            lock (_lock)
                return _data.HadLogin;
        }
        set
        {
            lock (_lock)
            {
                if (_data.HadLogin == value)
                    return;
                _data.HadLogin = value;
                Save();
            }
        }
    }

    public static bool IsValidUrl(string url) =>
        Uri.TryCreate(url, UriKind.Absolute, out var uri)
        && uri.Scheme is "https" or "http"
        && uri.AbsolutePath.Trim('/').Length > 0;

    public void Update(string url, string? token, IEnumerable<AlertType> disabled)
    {
        lock (_lock)
        {
            if (token is null && url != _data.Url && !SameServer(url, _data.Url))
                _data.Token = "";
            _data.Url = url;
            _data.Token = token ?? _data.Token;
            _data.Disabled = [.. disabled.Where(Enum.IsDefined).Distinct().Order()];
            if (_data.Disabled.Contains(AlertType.Claimed))
                _claims.Clear();
            Save();
        }
    }

    public void QueueClaim(Alert alert)
    {
        lock (_lock)
        {
            if (_data.Url.Length == 0 || _data.Disabled.Contains(AlertType.Claimed))
                return;
            if (_claims.Count >= MaxPendingClaims)
                _claims.Dequeue();
            _claims.Enqueue(alert);
        }
    }

    public async Task ProcessAsync(IReadOnlyList<AlertCondition> conditions, CancellationToken cancellationToken)
    {
        List<AlertCondition> unsent;
        lock (_lock)
        {
            var active = conditions.Select(c => c.Key).ToHashSet();
            if (_data.Sent.RemoveAll(key => !key.Contains(':') && !active.Contains(key)) > 0)
                Save();
            if (_data.Url.Length == 0)
                return;
            unsent = conditions.Where(c => !_data.Disabled.Contains(c.Type) && !_data.Sent.Contains(SentKey(c))).ToList();
        }
        foreach (var condition in unsent)
        {
            if (await SendAsync(condition.Alert, cancellationToken) is not null)
                return;
            lock (_lock)
            {
                _data.Sent.Add(SentKey(condition));
                if (_data.Sent.Count > MaxSent)
                    _data.Sent.RemoveAt(0);
                Save();
            }
        }
        while (true)
        {
            Alert? claim;
            lock (_lock)
            {
                if (!_claims.TryPeek(out claim))
                    return;
            }
            if (await SendAsync(claim, cancellationToken) is not null)
                return;
            lock (_lock)
            {
                if (_claims.TryPeek(out var current) && current == claim)
                    _claims.Dequeue();
            }
        }
    }

    /// <returns>An error message, or null if the alert was sent.</returns>
    public async Task<string?> SendAsync(Alert alert, CancellationToken cancellationToken)
    {
        string url, token;
        lock (_lock)
            (url, token) = (_data.Url, _data.Token);
        if (!IsValidUrl(url))
            return "No ntfy topic URL is set";
        var topicUrl = new Uri(url.TrimEnd('/'));
        var body = new JsonObject
        {
            ["topic"] = topicUrl.Segments[^1],
            ["title"] = label() is { } prefix ? $"{prefix}: {alert.Title}" : alert.Title,
            ["message"] = alert.Message,
            ["priority"] = alert.Urgent ? 4 : 3,
        };
        if (alert.Click is not null)
            body["click"] = alert.Click;
        try
        {
            using var request = new HttpRequestMessage(HttpMethod.Post, new Uri(topicUrl, "."));
            request.Content = new StringContent(body.ToJsonString(), Encoding.UTF8, "application/json");
            if (token.Length > 0)
                request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
            using var http = httpFactory.CreateClient(nameof(Alerts));
            using var response = await http.SendAsync(request, cancellationToken);
            if (response.IsSuccessStatusCode)
                return null;
            logger.LogWarning("ntfy rejected the alert: {Status}", (int)response.StatusCode);
            return $"ntfy answered {(int)response.StatusCode} {response.ReasonPhrase}";
        }
        catch (Exception ex) when (ex is HttpRequestException || (ex is OperationCanceledException && !cancellationToken.IsCancellationRequested))
        {
            logger.LogWarning("ntfy is not reachable: {Error}", ex.Message);
            return $"ntfy is not reachable: {ex.Message}";
        }
    }

    private static string SentKey(AlertCondition condition) => condition.Permanent ? $"once:{condition.Key}" : condition.Key;

    private static bool SameServer(string a, string b) =>
        Uri.TryCreate(a, UriKind.Absolute, out var first)
        && Uri.TryCreate(b, UriKind.Absolute, out var second)
        && first.GetLeftPart(UriPartial.Authority) == second.GetLeftPart(UriPartial.Authority);

    private void Save() => JsonFile.Save(filePath, _data, JsonFile.Types.AlertData);
}
