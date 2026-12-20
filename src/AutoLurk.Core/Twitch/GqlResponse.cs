using System.Text.Json;
using System.Text.Json.Serialization;

namespace AutoLurk.Core.Twitch;

/// <summary>One entry of a batched GQL response, read straight into <typeparamref name="T"/>.</summary>
internal sealed record GqlResponse<T>(
    [property: JsonPropertyName("data")] T? Data,
    [property: JsonPropertyName("errors")] List<GqlError>? Errors,
    [property: JsonPropertyName("error")] JsonElement? Error,
    [property: JsonPropertyName("message")] JsonElement? Message);

internal sealed record GqlError([property: JsonPropertyName("message")] string? Message);

internal sealed record PointsContextData([property: JsonPropertyName("community")] PointsContextCommunity? Community);

internal sealed record PointsContextCommunity([property: JsonPropertyName("channel")] PointsContextChannel? Channel);

internal sealed record PointsContextChannel(
    [property: JsonPropertyName("id"), JsonNumberHandling(JsonNumberHandling.AllowReadingFromString)] long Id,
    [property: JsonPropertyName("self")] PointsContextSelf? Self);

internal sealed record PointsContextSelf([property: JsonPropertyName("communityPoints")] PointsContextBalance? CommunityPoints);

internal sealed record PointsContextBalance(
    [property: JsonPropertyName("balance"), JsonNumberHandling(JsonNumberHandling.AllowReadingFromString)] int Balance,
    [property: JsonPropertyName("availableClaim")] PointsContextClaim? AvailableClaim);

internal sealed record PointsContextClaim([property: JsonPropertyName("id")] string? Id);
