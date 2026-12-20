using System.Text.Json;
using System.Text.Json.Serialization;

namespace AutoLurk.Core.Settings;

public static class SettingsStore
{
    private static readonly CoreJsonContext Json = new(new JsonSerializerOptions
    {
        WriteIndented = true,
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        Converters = { new JsonStringEnumConverter<PriorityMode>(JsonNamingPolicy.SnakeCaseLower) },
    });

    public static AppSettings Load(string path)
    {
        if (!File.Exists(path))
            return new AppSettings();
        try
        {
            var settings = JsonSerializer.Deserialize(File.ReadAllText(path), Json.AppSettings) ?? new AppSettings();
            settings.Priority ??= [];
            settings.BadgeChannels ??= [];
            settings.PointsChannels ??= [];
            settings.Exclude = new SortedSet<string>(settings.Exclude ?? [], StringComparer.Ordinal);
            return settings;
        }
        catch (JsonException)
        {
            File.Copy(path, path + ".bak", overwrite: true);
            return new AppSettings();
        }
    }

    public static void Save(string path, AppSettings settings)
    {
        var temp = path + ".tmp";
        File.WriteAllText(temp, JsonSerializer.Serialize(settings, Json.AppSettings));
        File.Move(temp, path, overwrite: true);
    }
}
