using System.Text.Json.Serialization;

namespace AutoLurk.Core.Mining;

/// <summary>The fields of a campaign's details that AutoLurk reads, named as Twitch returns them.</summary>
internal sealed record CachedCampaign(
    [property: JsonPropertyName("id")] string? Id,
    [property: JsonPropertyName("name")] string? Name,
    [property: JsonPropertyName("status")] string? Status,
    [property: JsonPropertyName("startAt")] string? StartAt,
    [property: JsonPropertyName("endAt")] string? EndAt,
    [property: JsonPropertyName("accountLinkURL")] string? AccountLinkUrl,
    [property: JsonPropertyName("game")] CachedGame? Game,
    [property: JsonPropertyName("allow")] CachedAllow? Allow,
    [property: JsonPropertyName("timeBasedDrops")] List<CachedDrop>? TimeBasedDrops);

internal sealed record CachedGame(
    [property: JsonPropertyName("id")] string? Id,
    [property: JsonPropertyName("name")] string? Name,
    [property: JsonPropertyName("displayName")] string? DisplayName,
    [property: JsonPropertyName("slug")] string? Slug,
    [property: JsonPropertyName("boxArtURL")] string? BoxArtUrl);

internal sealed record CachedAllow(
    [property: JsonPropertyName("isEnabled")] bool? IsEnabled,
    [property: JsonPropertyName("channels")] List<CachedChannel>? Channels);

internal sealed record CachedChannel(
    [property: JsonPropertyName("id")] string? Id,
    [property: JsonPropertyName("name")] string? Name,
    [property: JsonPropertyName("displayName")] string? DisplayName);

internal sealed record CachedDrop(
    [property: JsonPropertyName("id")] string? Id,
    [property: JsonPropertyName("name")] string? Name,
    [property: JsonPropertyName("startAt")] string? StartAt,
    [property: JsonPropertyName("endAt")] string? EndAt,
    [property: JsonPropertyName("requiredMinutesWatched")] int? RequiredMinutesWatched,
    [property: JsonPropertyName("preconditionDrops")] List<CachedDropRef>? PreconditionDrops,
    [property: JsonPropertyName("benefitEdges")] List<CachedBenefitEdge>? BenefitEdges);

internal sealed record CachedDropRef([property: JsonPropertyName("id")] string? Id);

internal sealed record CachedBenefitEdge([property: JsonPropertyName("benefit")] CachedBenefit? Benefit);

internal sealed record CachedBenefit(
    [property: JsonPropertyName("id")] string? Id,
    [property: JsonPropertyName("name")] string? Name,
    [property: JsonPropertyName("imageAssetURL")] string? ImageAssetUrl,
    [property: JsonPropertyName("distributionType")] string? DistributionType);

internal sealed class CachedEntry
{
    [JsonPropertyName("fingerprint")] public string Fingerprint { get; set; } = "";
    [JsonPropertyName("fetched_at")] public DateTimeOffset FetchedAt { get; set; }
    [JsonPropertyName("seen_at")] public DateTimeOffset? SeenAt { get; set; }
    [JsonPropertyName("details")] public CachedCampaign? Details { get; set; }
}
