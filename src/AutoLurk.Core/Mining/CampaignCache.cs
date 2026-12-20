using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.Json.Serialization;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Mining;

/// <summary>Campaign details shared by all accounts, kept on disk and only loaded during a refresh.</summary>
internal sealed class CampaignCache(string directory)
{
    private static readonly TimeSpan MaxAge = TimeSpan.FromHours(24);
    private static readonly TimeSpan UnseenMaxAge = TimeSpan.FromDays(2);
    private static readonly CoreJsonContext Json = new(new JsonSerializerOptions
    {
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    });
    private readonly string _filePath = Path.Combine(directory, "campaigns.json");
    private readonly SemaphoreSlim _gate = new(1, 1);

    public static CampaignCache Shared { get; } = new(AppPaths.Cache);

    public static string Fingerprint(JsonNode listing) =>
        string.Join('|', listing.Str("status"), listing.Str("startAt"), listing.Str("endAt"), listing.Str("name"));

    public async Task<Snapshot> ReadAsync(CancellationToken cancellationToken)
    {
        await _gate.WaitAsync(cancellationToken);
        try
        {
            return new Snapshot(Load());
        }
        finally
        {
            _gate.Release();
        }
    }

    /// <summary>Stores fetched details and marks the listed campaigns as seen. Campaigns no account has listed for a while are dropped.</summary>
    public async Task UpdateAsync(
        IEnumerable<string> listed, IReadOnlyDictionary<string, (string Fingerprint, JsonObject Details)> fetched, CancellationToken cancellationToken)
    {
        await _gate.WaitAsync(cancellationToken);
        try
        {
            var entries = Load();
            var now = DateTimeOffset.UtcNow;
            foreach (var (id, (fingerprint, details)) in fetched)
            {
                if (ToCached(details) is { } cached)
                    entries[id] = new CachedEntry { Fingerprint = fingerprint, FetchedAt = now, SeenAt = now, Details = cached };
            }
            foreach (var id in listed)
            {
                if (entries.TryGetValue(id, out var entry))
                    entry.SeenAt = now;
            }
            foreach (var id in entries.Where(kv => now - (kv.Value.SeenAt ?? kv.Value.FetchedAt) > UnseenMaxAge).Select(kv => kv.Key).ToList())
                entries.Remove(id);
            Save(entries);
        }
        finally
        {
            _gate.Release();
        }
    }

    private static CachedCampaign? ToCached(JsonObject details)
    {
        try
        {
            return details.Deserialize(Json.CachedCampaign);
        }
        catch (Exception ex) when (ex is JsonException or InvalidOperationException or FormatException)
        {
            return null;
        }
    }

    private void Save(Dictionary<string, CachedEntry> entries)
    {
        try
        {
            Directory.CreateDirectory(directory);
            var temp = _filePath + ".tmp";
            using (var stream = File.Create(temp))
                JsonSerializer.Serialize(stream, entries, Json.DictionaryStringCachedEntry);
            File.Move(temp, _filePath, overwrite: true);
        }
        catch (IOException)
        {
        }
        catch (UnauthorizedAccessException)
        {
        }
    }

    private Dictionary<string, CachedEntry> Load()
    {
        try
        {
            if (!File.Exists(_filePath))
                return [];
            using var stream = File.OpenRead(_filePath);
            return JsonSerializer.Deserialize(stream, Json.DictionaryStringCachedEntry) ?? [];
        }
        catch (Exception ex) when (ex is JsonException or IOException or UnauthorizedAccessException)
        {
            return [];
        }
    }

    /// <summary>The cache as read at the start of one refresh.</summary>
    public sealed class Snapshot(Dictionary<string, CachedEntry> entries)
    {
        public JsonObject? Get(string id, string fingerprint, bool allowStale = false)
        {
            if (!entries.TryGetValue(id, out var entry)
                || entry.Fingerprint != fingerprint
                || entry.Details is not { } details
                || (!allowStale && DateTimeOffset.UtcNow - entry.FetchedAt > MaxAge))
                return null;
            return JsonSerializer.SerializeToNode(details, Json.CachedCampaign) as JsonObject;
        }
    }
}
