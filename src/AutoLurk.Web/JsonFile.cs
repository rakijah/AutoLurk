using System.Text.Json;
using System.Text.Json.Serialization.Metadata;

namespace AutoLurk.Web;

public static class JsonFile
{
    internal static readonly WebJsonContext Types = new(new JsonSerializerOptions
    {
        WriteIndented = true,
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
    });

    public static T Load<T>(string path, JsonTypeInfo<T> type) where T : new()
    {
        if (!File.Exists(path))
            return new T();
        try
        {
            return JsonSerializer.Deserialize(File.ReadAllText(path), type) ?? new T();
        }
        catch (JsonException)
        {
            File.Copy(path, path + ".bak", overwrite: true);
            return new T();
        }
    }

    public static void Save<T>(string path, T value, JsonTypeInfo<T> type)
    {
        var temp = path + ".tmp";
        File.WriteAllText(temp, JsonSerializer.Serialize(value, type));
        File.Move(temp, path, overwrite: true);
    }
}
