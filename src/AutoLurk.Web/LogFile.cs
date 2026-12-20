using System.Text.Json;

namespace AutoLurk.Web;

/// <summary>The log of one account, one JSON entry per line.</summary>
public sealed class LogFile(string path, int maxEntries)
{
    private static readonly WebJsonContext Json = new(new JsonSerializerOptions { PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower });

    private int _lines;

    public List<LogEntry> Load()
    {
        if (!File.Exists(path))
            return [];
        var entries = new List<LogEntry>();
        foreach (var line in File.ReadLines(path))
        {
            _lines++;
            try
            {
                if (JsonSerializer.Deserialize(line, Json.LogEntry) is { } entry)
                    entries.Add(entry);
            }
            catch (JsonException)
            {
            }
        }
        return entries.Count > maxEntries ? entries[^maxEntries..] : entries;
    }

    /// <summary>Appends the entry, and rewrites the file with the last entries once it has twice as many.</summary>
    public void Append(LogEntry entry, IEnumerable<LogEntry> kept)
    {
        if (_lines >= maxEntries * 2)
        {
            var temp = path + ".tmp";
            File.WriteAllLines(temp, kept.Select(e => JsonSerializer.Serialize(e, Json.LogEntry)));
            File.Move(temp, path, overwrite: true);
            _lines = kept.Count();
            return;
        }
        File.AppendAllText(path, JsonSerializer.Serialize(entry, Json.LogEntry) + "\n");
        _lines++;
    }
}
