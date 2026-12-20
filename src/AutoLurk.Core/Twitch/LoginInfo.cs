using System.Web;

namespace AutoLurk.Core.Twitch;

public sealed class LoginInfo
{
    public static Uri RedirectUri { get; } = new("https://www.twitch.tv/");

    private TaskCompletionSource<string>? _pending;
    private string? _state;

    public string Status { get; private set; } = "Logged out";

    public long? UserId { get; private set; }

    public string? Username { get; private set; }

    public DateTimeOffset? ExpiresAt { get; private set; }

    public Uri? AuthorizeUri { get; private set; }

    public bool IsLoginPending => AuthorizeUri is not null;

    public bool IsLoggedIn => UserId is not null;

    public event EventHandler? Updated;
    public event EventHandler<string>? LoginExpired;

    internal void NotifyExpired(string reason) => LoginExpired?.Invoke(this, reason);

    public void Update(string status, long? userId, string? username = null, DateTimeOffset? expiresAt = null)
    {
        Status = status;
        UserId = userId;
        Username = username;
        ExpiresAt = expiresAt;
        Updated?.Invoke(this, EventArgs.Empty);
    }

    public bool IsRedirect(Uri uri) =>
        uri.GetLeftPart(UriPartial.Path).Equals(RedirectUri.AbsoluteUri, StringComparison.OrdinalIgnoreCase)
        && (uri.Fragment.Contains("access_token=") || uri.Fragment.Contains("error=") || uri.Query.Contains("error="));

    public bool CompleteLogin(Uri redirect)
    {
        var values = HttpUtility.ParseQueryString(redirect.Fragment.TrimStart('#'));
        var query = HttpUtility.ParseQueryString(redirect.Query);
        var error = values["error_description"] ?? values["error"] ?? query["error_description"] ?? query["error"];
        if (error is not null)
        {
            Status = $"Login failed: {error}";
            return false;
        }
        if (values["access_token"] is not { Length: > 0 } token || values["state"] != _state)
        {
            Status = "Login failed: invalid response";
            return false;
        }
        return _pending?.TrySetResult(token) ?? false;
    }

    internal async Task<string> RequestLoginAsync(
        Uri authorizeUri, string state, string status, CancellationToken cancellationToken)
    {
        _state = state;
        _pending = new TaskCompletionSource<string>(TaskCreationOptions.RunContinuationsAsynchronously);
        Update(status, null);
        AuthorizeUri = authorizeUri;
        try
        {
            using (cancellationToken.Register(() => _pending.TrySetCanceled(cancellationToken)))
            {
                return await _pending.Task;
            }
        }
        finally
        {
            AuthorizeUri = null;
            _pending = null;
            _state = null;
        }
    }
}
