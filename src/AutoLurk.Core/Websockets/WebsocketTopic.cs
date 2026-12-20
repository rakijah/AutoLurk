using System.Text.Json.Nodes;

namespace AutoLurk.Core.Websockets;

public static class TopicNames
{
    public const string UserDrops = "user-drop-events";
    public const string UserNotifications = "onsite-notifications";
    public const string UserPoints = "community-points-user-v1";
    public const string ChannelStreamState = "video-playback-by-id";
    public const string ChannelStreamUpdate = "broadcast-settings-update";
    public const string ChannelRaid = "raid";
}

public sealed class WebsocketTopic(string name, long targetId, Func<long, JsonObject, Task> process)
    : IEquatable<WebsocketTopic>
{
    public string Id { get; } = Format(name, targetId);

    public static string Format(string name, long targetId) => $"{name}.{targetId}";

    public Task ProcessAsync(JsonObject message) => process(targetId, message);

    public bool Equals(WebsocketTopic? other) => other is not null && Id == other.Id;

    public override bool Equals(object? obj) => obj is WebsocketTopic other && Equals(other);

    public override int GetHashCode() => Id.GetHashCode();

    public override string ToString() => Id;
}
