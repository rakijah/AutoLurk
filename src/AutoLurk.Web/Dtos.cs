using AutoLurk.Core.Mining;
using AutoLurk.Core.Settings;

namespace AutoLurk.Web;

public sealed record StatusDto(
    MinerActivity State,
    string Status,
    bool Paused,
    DateTimeOffset? LastUpdated,
    string? Error,
    LoginDto Login,
    ProgressDto? Progress,
    PinDto? Pinned,
    IReadOnlyList<AttentionDto> Attention,
    IReadOnlyList<ChannelDto> Channels,
    IReadOnlyList<ChannelDto> Watching,
    IReadOnlyList<ChannelDto> PointsChannels,
    IReadOnlyList<OutsideWatchDto> Outside,
    bool DropPausedOutside,
    IReadOnlyList<WebsocketDto> Websockets,
    int InventoryRevision,
    int HistoryRevision,
    int LogRevision,
    int PointsRevision);

public sealed record OutsideWatchDto(long ChannelId, string Login, string Name, OutsideKind Kind, string? AvatarUrl, ChannelDto? Channel, bool InPointsList);

public sealed record LoginDto(string Status, bool LoggedIn, string? Username, DateTimeOffset? ExpiresAt, string? AuthorizeUrl);

public sealed record ProgressDto(
    string CampaignId,
    string DropId,
    string Game,
    string Campaign,
    string ImageUrl,
    double CampaignProgress,
    int ClaimedDrops,
    int TotalDrops,
    int CampaignRemainingMinutes,
    string Rewards,
    IReadOnlyList<BenefitDto> Benefits,
    double DropProgress,
    int CurrentMinutes,
    int RequiredMinutes,
    DateTimeOffset EndsAt);

public sealed record PinDto(string Id, string Name, string Game);

public enum AttentionKind
{
    ClaimReward,
    LinkAccount,
}

public sealed record AttentionDto(AttentionKind Kind, string DropId, string Rewards, string Campaign, string Game, string Url);

public sealed record ChannelDto(
    string Id,
    string Name,
    string Login,
    string? Game,
    int? Viewers,
    bool Online,
    bool Pending,
    bool Drops,
    bool Restricted,
    bool Watching,
    WatchReason? Reason,
    int? Points,
    StreakState? Streak,
    int? StreakCount,
    string? AvatarUrl);

public sealed record WebsocketDto(int Number, string Status, int Topics);

public enum CampaignStatus
{
    Active,
    Upcoming,
    Expired,
}

public sealed record CampaignDto(
    string Id,
    string Name,
    string Game,
    string ImageUrl,
    string LinkUrl,
    bool Linked,
    bool NeedsLink,
    bool HasBadgeOrEmote,
    bool IsReward,
    bool IsChannelBadge,
    CampaignStatus Status,
    DateTimeOffset StartsAt,
    DateTimeOffset EndsAt,
    bool Finished,
    bool Excluded,
    bool Ignored,
    bool Pinned,
    bool CanPin,
    int ChannelCount,
    IReadOnlyList<string> ChannelNames,
    CampaignChannelDto? Channel,
    IReadOnlyList<DropDto> Drops);

public sealed record CampaignChannelDto(string Name, string Login, bool Checked, bool Online, bool SameGame);

public enum DropStatus
{
    Progress,
    Upcoming,
    ReadyToClaim,
    LinkToClaim,
    ClaimOnTwitch,
    Earned,
    Claimed,
    Unavailable,
    Unknown,
    Ignored,
}

public enum BenefitKind
{
    Badge,
    Emote,
    GameItem,
}

public sealed record BenefitDto(string Name, BenefitKind Kind, string ImageUrl);

public sealed record DropDto(
    string Id,
    string Name,
    IReadOnlyList<BenefitDto> Benefits,
    int CurrentMinutes,
    int RequiredMinutes,
    double Progress,
    DropStatus Status,
    bool Ignored,
    DateTimeOffset StartsAt,
    DateTimeOffset EndsAt);

public sealed record SettingsDto(
    bool MineBadges,
    bool MineEmotes,
    bool MineGameItems,
    bool AvailableDropsCheck,
    PriorityMode PriorityMode,
    IReadOnlyList<string> Priority,
    IReadOnlyList<string> Exclude,
    IReadOnlyList<ChannelEntryDto>? BadgeChannels,
    IReadOnlyList<PointsChannelOptionsDto>? PointsChannels,
    int SearchIntervalMinutes = AppSettings.DefaultSearchInterval,
    int CampaignUpdateMinutes = AppSettings.DefaultCampaignUpdate,
    int StallTimeoutMinutes = AppSettings.DefaultStallTimeout);

public sealed record ChannelEntryDto(long Id, string Login, string? Name, string? AvatarUrl);

public sealed record PointsChannelOptionsDto(
    long Id,
    string Login,
    string? Name,
    string? AvatarUrl,
    bool Points = true,
    bool Streak = true,
    bool Badge = true);

public sealed record CategoryDto(string Name, string? BoxArtUrl);

public sealed record SettingsResponse(
    SettingsDto Settings,
    IReadOnlyList<CategoryDto> Games,
    IReadOnlyList<BadgeChannelDto> BadgeChannels,
    IReadOnlyList<PointsChannelDto> PointsChannels);

public enum PointsChannelState
{
    NotChecked,
    NotFound,
    Offline,
    Live,
}

public sealed record PointsChannelDto(long Id, PointsChannelState State, int? Points);

public sealed record EarnedPointsDto(
    string Login,
    string Name,
    int Total,
    int Watching,
    int Streaks,
    int Bonus,
    int Other,
    int StreaksKept,
    DateTimeOffset FirstEarned,
    DateTimeOffset LastEarned,
    string? AvatarUrl);

public sealed class EarnedPoints
{
    public long ChannelId { get; set; }
    public string Login { get; set; } = "";
    public string Name { get; set; } = "";
    public Dictionary<string, int> Reasons { get; set; } = [];
    public int StreaksKept { get; set; }

    public DateTimeOffset FirstEarned { get; set; }
    public DateTimeOffset LastEarned { get; set; }
}

public enum BadgeChannelState
{
    NotChecked,
    NotFound,
    NoBadge,
    Upcoming,
    Active,
    Earned,
}

public sealed record BadgeChannelDto(
    long Id,
    BadgeChannelState State,
    int CurrentMinutes,
    int RequiredMinutes,
    DateTimeOffset? StartsAt,
    DateTimeOffset? EndsAt);

public sealed record AlertSettingsDto(string Url, bool HasToken, IReadOnlyList<AlertType> Disabled);

/// <param name="Token">Null keeps the saved token, an empty string removes it.</param>
public sealed record AlertSettingsUpdate(string? Url, string? Token, IReadOnlyList<AlertType>? Disabled);

public sealed record LoginRequest(string? Url);

public sealed record PinRequest(string? Id);

public sealed record AccountDto(string Id, string? Username, bool LoggedIn, MinerActivity State, string? AvatarUrl);

public sealed record AccountOrderRequest(List<string>? Ids);

public sealed record ErrorDto(string Message);

public sealed record AccountIdDto(string Id);

public sealed record LogEntry(DateTimeOffset Time, string Message);

public sealed class ClaimedDrop
{
    public string Id { get; set; } = "";
    public DateTimeOffset ClaimedAt { get; set; }
    public string Game { get; set; } = "";
    public string Campaign { get; set; } = "";
    public string Rewards { get; set; } = "";
    public string ImageUrl { get; set; } = "";
}
