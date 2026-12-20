using System.Security.Cryptography;
using AutoLurk.Core;

namespace AutoLurk.Web;

public sealed class AccountEntry
{
    public string Id { get; set; } = "";
    public string? Username { get; set; }
    public string? AvatarUrl { get; set; }
}

/// <summary>Runs one <see cref="AccountMiner"/> per Twitch account.</summary>
public sealed class AccountManager : BackgroundService
{
    private readonly IHttpClientFactory _httpFactory;
    private readonly ILoggerFactory _loggerFactory;
    private readonly ILogger<AccountManager> _logger;
    private readonly Lock _lock = new();
    private readonly List<AccountEntry> _entries;
    private readonly List<RunningAccount> _accounts = [];
    private CancellationToken? _stopping;

    private sealed record RunningAccount(AccountMiner Miner)
    {
        public CancellationTokenSource? Stop { get; set; }
        public Task Task { get; set; } = Task.CompletedTask;
    }

    public AccountManager(IHttpClientFactory httpFactory, ILoggerFactory loggerFactory, ILogger<AccountManager> logger)
    {
        _httpFactory = httpFactory;
        _loggerFactory = loggerFactory;
        _logger = logger;
        _entries = File.Exists(AppPaths.AccountList) ? JsonFile.Load(AppPaths.AccountList, JsonFile.Types.ListAccountEntry) : [];
        _entries.RemoveAll(e => e.Id.Length == 0);
        if (_entries.Count == 0)
            _entries.Add(new AccountEntry { Id = NewId() });
        SaveList();
        foreach (var entry in _entries)
            _accounts.Add(new RunningAccount(CreateMiner(entry)));
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        lock (_lock)
        {
            _stopping = stoppingToken;
            foreach (var account in _accounts)
                Start(account);
        }
        await Task.Delay(Timeout.Infinite, stoppingToken).ConfigureAwait(ConfigureAwaitOptions.SuppressThrowing);
        List<Task> running;
        lock (_lock)
            running = _accounts.Select(a => a.Task).ToList();
        await Task.WhenAll(running);
    }

    public AccountMiner? Get(string id)
    {
        lock (_lock)
            return _accounts.FirstOrDefault(a => a.Miner.Id == id)?.Miner;
    }

    public async Task<List<AccountDto>> ListAsync()
    {
        List<AccountMiner> miners;
        lock (_lock)
            miners = _accounts.Select(a => a.Miner).ToList();
        return [.. await Task.WhenAll(miners.Select(m => m.GetSummaryAsync()))];
    }

    public Task PingAllAsync()
    {
        lock (_lock)
            return Task.WhenAll(_accounts.Select(a => a.Miner.PingAsync()));
    }

    public string Add()
    {
        var entry = new AccountEntry { Id = NewId() };
        var account = new RunningAccount(CreateMiner(entry));
        lock (_lock)
        {
            _entries.Add(entry);
            _accounts.Add(account);
            SaveList();
            if (_stopping is not null)
                Start(account);
        }
        _logger.LogInformation("Added account {Id}", entry.Id);
        return entry.Id;
    }

    /// <returns>An error message, or null if the accounts were put in the given order.</returns>
    public string? Reorder(List<string>? ids)
    {
        lock (_lock)
        {
            if (ids is null || ids.Count != _entries.Count || !ids.Order().SequenceEqual(_entries.Select(e => e.Id).Order()))
                return "The account list has changed. Reload the page.";
            _entries.Sort((a, b) => IndexOf(a.Id).CompareTo(IndexOf(b.Id)));
            _accounts.Sort((a, b) => IndexOf(a.Miner.Id).CompareTo(IndexOf(b.Miner.Id)));
            SaveList();
            return null;
        }

        int IndexOf(string id) => ids.IndexOf(id);
    }

    /// <returns>An error message, or null if the account was removed.</returns>
    public async Task<string?> RemoveAsync(string id)
    {
        RunningAccount? account;
        lock (_lock)
        {
            account = _accounts.FirstOrDefault(a => a.Miner.Id == id);
            if (account is null)
                return "This account doesn't exist";
            if (_accounts.Count == 1)
                return "The last account can't be removed";
            _accounts.Remove(account);
            _entries.RemoveAll(e => e.Id == id);
            SaveList();
        }
        await account.Miner.RevokeLoginAsync();
        if (account.Stop is { } stop)
            await stop.CancelAsync();
        await account.Task;
        account.Stop?.Dispose();
        account.Miner.Dispose();
        try
        {
            Directory.Delete(AccountPaths.For(id).Directory, recursive: true);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            _logger.LogWarning("Deleting the files of account {Id} failed: {Error}", id, ex.Message);
        }
        _logger.LogInformation("Removed account {Id}", id);
        return null;
    }

    private AccountMiner CreateMiner(AccountEntry entry)
    {
        AccountMiner? miner = null;
        miner = new AccountMiner(entry.Id, AccountPaths.For(entry.Id), AlertLabel, _httpFactory, _loggerFactory)
        {
            Username = entry.Username,
            AvatarUrl = entry.AvatarUrl,
        };
        miner.UsernameChanged += (_, username) =>
        {
            lock (_lock)
            {
                entry.Username = username;
                SaveList();
            }
        };
        miner.AvatarChanged += (_, url) =>
        {
            lock (_lock)
            {
                entry.AvatarUrl = url;
                SaveList();
            }
        };
        return miner;

        string? AlertLabel()
        {
            lock (_lock)
                return _accounts.Count > 1 ? miner?.Username ?? entry.Id : null;
        }
    }

    private void Start(RunningAccount account)
    {
        account.Stop = CancellationTokenSource.CreateLinkedTokenSource(_stopping!.Value);
        var token = account.Stop.Token;
        account.Task = Task.Run(() => account.Miner.RunAsync(token));
    }

    private void SaveList()
    {
        try
        {
            JsonFile.Save(AppPaths.AccountList, _entries, JsonFile.Types.ListAccountEntry);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            _logger.LogError("Saving the account list failed: {Error}", ex.Message);
        }
    }

    private static string NewId() => Convert.ToHexStringLower(RandomNumberGenerator.GetBytes(4));
}
