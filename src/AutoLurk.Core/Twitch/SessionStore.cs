using System.Text.Json;

namespace AutoLurk.Core.Twitch;

public sealed class SessionData
{
    public string? DeviceId { get; set; }
    public string? AccessToken { get; set; }
}

public sealed class SessionStore(string path)
{
    private static readonly CoreJsonContext Json = new(new JsonSerializerOptions
    {
        WriteIndented = true,
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
    });

    public SessionData Load()
    {
        try
        {
            if (File.Exists(path))
                return JsonSerializer.Deserialize(File.ReadAllText(path), Json.SessionData) ?? new SessionData();
        }
        catch (JsonException)
        {
        }
        return new SessionData();
    }

    public void Save(SessionData data)
    {
        var temp = path + ".tmp";
        File.WriteAllText(temp, JsonSerializer.Serialize(data, Json.SessionData));
        File.Move(temp, path, overwrite: true);
    }

    public void Delete() => File.Delete(path);
}
