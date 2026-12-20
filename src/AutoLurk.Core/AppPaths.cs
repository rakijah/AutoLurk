namespace AutoLurk.Core;

public static class AppPaths
{
    public static string BaseDirectory { get; } =
        Environment.GetEnvironmentVariable("AUTOLURK_DATA") is { Length: > 0 } data
            ? Path.GetFullPath(data)
            : AppContext.BaseDirectory;
    public static string Accounts { get; } = Path.Combine(BaseDirectory, "accounts");
    public static string AccountList { get; } = Path.Combine(BaseDirectory, "accounts.json");
    public static string Cache { get; } = Path.Combine(BaseDirectory, "cache");
}

public sealed record AccountPaths(string Directory)
{
    public static AccountPaths For(string id) => new(Path.Combine(AppPaths.Accounts, id));

    public string Settings => Path.Combine(Directory, "settings.json");
    public string Session => Path.Combine(Directory, "session.json");
    public string History => Path.Combine(Directory, "history.json");
    public string Points => Path.Combine(Directory, "points.json");
    public string Notifications => Path.Combine(Directory, "notifications.json");
    public string Log => Path.Combine(Directory, "log.jsonl");
}
