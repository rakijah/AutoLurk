using AutoLurk.Core.Mining;
using AutoLurk.Core.Models;
using AutoLurk.Core.Settings;

namespace AutoLurk.Web;

internal static class DtoMapper
{
    private const int MaxListedChannels = 30;
    private static readonly TimeSpan ClaimGracePeriod = TimeSpan.FromHours(24);
    private const string TwitchInventoryUrl = "https://www.twitch.tv/drops/inventory";

    public static LoginDto Login(Miner miner) => new(
        miner.Login.Status,
        miner.Login.IsLoggedIn,
        miner.Login.Username,
        miner.Login.ExpiresAt,
        miner.Login.AuthorizeUri?.AbsoluteUri);

    public static ProgressDto? Progress(TimedDrop? drop)
    {
        if (drop is null)
            return null;
        var campaign = drop.Campaign;
        return new ProgressDto(
            campaign.Id,
            drop.Id,
            campaign.Game.Name,
            campaign.Name,
            HttpUrl(campaign.ImageUrl),
            campaign.Progress,
            campaign.ClaimedDrops,
            campaign.TotalDrops,
            Math.Max(campaign.RemainingMinutes, 0),
            drop.RewardsText(),
            drop.Benefits.Select(Benefit).ToList(),
            drop.Progress,
            Math.Min(drop.CurrentMinutes, drop.RequiredMinutes),
            drop.RequiredMinutes,
            drop.EndsAt);
    }

    public static List<AttentionDto> Attention(Miner miner) =>
        miner.Inventory
            .SelectMany(c => c.Drops)
            .Select(drop => (Drop: drop, Status: DropStatusOf(drop)))
            .Where(d => d.Status == DropStatus.ClaimOnTwitch || (d.Status == DropStatus.LinkToClaim && CanStillLink(d.Drop, miner.Settings)))
            .Select(d => new AttentionDto(
                d.Status == DropStatus.ClaimOnTwitch ? AttentionKind.ClaimReward : AttentionKind.LinkAccount,
                d.Drop.Id,
                d.Drop.RewardsText(),
                d.Drop.Campaign.Name,
                d.Drop.Campaign.Game.Name,
                d.Status == DropStatus.LinkToClaim && HttpUrl(d.Drop.Campaign.LinkUrl) is { Length: > 0 } link
                    ? link
                    : TwitchInventoryUrl))
            .ToList();

    private static bool CanStillLink(TimedDrop drop, AppSettings settings) =>
        DateTimeOffset.UtcNow < drop.Campaign.EndsAt + ClaimGracePeriod
        && !settings.Exclude.Contains(drop.Campaign.Game.Name)
        && (settings.MineGameItems || drop.Campaign.Prioritized);

    public static ChannelDto Channel(Channel channel, Miner miner)
    {
        var points = miner.Points.Get(channel.Id);
        var watched = miner.Watched.FirstOrDefault(w => w.Channel.Equals(channel));
        return new(
            channel.Id.ToString(),
            channel.Name,
            channel.Login,
            channel.Game?.Name,
            channel.Viewers,
            channel.Online,
            channel.PendingOnline,
            channel.DropsEnabled,
            channel.AclBased,
            watched.Channel is not null,
            watched.Channel is not null ? watched.Reason : null,
            miner.Points.Balance(channel.Id),
            points?.Streak,
            points?.StreakCount,
            Avatar(channel.Login, miner));
    }

    public static PointsChannelDto PointsChannel(long id, Miner miner)
    {
        if (miner.Points.UnknownIds.Contains(id))
            return new(id, PointsChannelState.NotFound, null);
        if (miner.Points.Get(id) is not { } points)
            return new(id, PointsChannelState.NotChecked, null);
        return new(id, points.Channel.Online ? PointsChannelState.Live : PointsChannelState.Offline, miner.Points.Balance(id));
    }

    public static ChannelEntryDto ChannelEntry(ChannelEntry entry) =>
        new(entry.Id, entry.Login, entry.Name, HttpUrl(entry.AvatarUrl ?? "") is { Length: > 0 } url ? url : null);

    public static CategoryDto Category(string name, string? boxArtUrl) =>
        new(name, HttpUrl(boxArtUrl ?? "") is { Length: > 0 } url ? url : null);

    public static string? Avatar(string login, Miner miner) =>
        miner.Avatars.GetValueOrDefault(login) is { } url && HttpUrl(url) is { Length: > 0 } valid ? valid : null;

    public static EarnedPointsDto Earned(EarnedPoints earned, Miner miner)
    {
        int Get(string reason) => earned.Reasons.GetValueOrDefault(reason);
        var total = earned.Reasons.Values.Sum();
        var watching = Get("WATCH");
        var streaks = Get(ChannelPoints.StreakReason);
        var bonus = Get(ChannelPoints.ClaimReason);
        return new(
            earned.Login,
            earned.Name,
            total,
            watching,
            streaks,
            bonus,
            total - watching - streaks - bonus,
            earned.StreaksKept,
            earned.FirstEarned,
            earned.LastEarned,
            Avatar(earned.Login, miner));
    }

    public static CampaignDto Campaign(DropsCampaign campaign, AppSettings settings)
    {
        var channels = campaign.AllowedChannels;
        return new CampaignDto(
            campaign.Id,
            campaign.Name,
            campaign.Game.Name,
            HttpUrl(campaign.ImageUrl),
            HttpUrl(campaign.LinkUrl),
            campaign.Linked,
            campaign.NeedsLink,
            campaign.HasBadgeOrEmote,
            campaign.IsReward,
            campaign.IsChannelBadge,
            campaign.Active ? CampaignStatus.Active : campaign.Upcoming ? CampaignStatus.Upcoming : CampaignStatus.Expired,
            campaign.StartsAt,
            campaign.EndsAt,
            campaign.Finished,
            settings.Exclude.Contains(campaign.Game.Name),
            campaign.IsIgnored,
            campaign.IsPinned,
            campaign.CanPin,
            channels.Count,
            channels.Take(MaxListedChannels).Select(c => c.Name).ToList(),
            channels.Count == 1 ? CampaignChannel(channels[0], campaign) : null,
            campaign.Drops.Select(Drop).ToList());
    }

    public static BadgeChannelDto BadgeChannel(long id, Miner miner)
    {
        if (miner.UnknownBadgeChannels.Contains(id))
            return new(id, BadgeChannelState.NotFound, 0, 0, null, null);
        var drops = miner.Inventory
            .Where(c => c.IsChannelBadge && c.AllowedChannels[0].Id == id)
            .SelectMany(c => c.Drops)
            .ToList();
        if (drops.Count == 0)
        {
            var checkedState = miner.CheckedBadgeChannels.Contains(id) ? BadgeChannelState.NoBadge : BadgeChannelState.NotChecked;
            return new(id, checkedState, 0, 0, null, null);
        }
        var now = DateTimeOffset.UtcNow;
        var drop = drops.Where(d => !d.IsClaimed).OrderBy(d => d.StartsAt).FirstOrDefault() ?? drops[0];
        var state = drop.IsClaimed ? BadgeChannelState.Earned
            : drop.StartsAt > now ? BadgeChannelState.Upcoming
            : BadgeChannelState.Active;
        return new(
            id,
            state,
            Math.Min(drop.CurrentMinutes, drop.RequiredMinutes),
            drop.RequiredMinutes,
            drop.StartsAt,
            drop.EndsAt);
    }

    private static CampaignChannelDto CampaignChannel(Channel channel, DropsCampaign campaign) =>
        new(channel.Name, channel.Login, channel.StatusChecked, channel.Online,
            campaign.IsChannelBadge || campaign.Game.IsSpecial || (channel.Game?.Equals(campaign.Game) ?? false));

    private static DropDto Drop(TimedDrop drop) => new(
        drop.Id,
        drop.Benefits.Count > 0 ? drop.RewardsText() : drop.Name,
        drop.Benefits.Select(Benefit).ToList(),
        Math.Min(drop.CurrentMinutes, drop.RequiredMinutes),
        drop.RequiredMinutes,
        drop.Progress,
        DropStatusOf(drop),
        drop.IsIgnored,
        drop.StartsAt,
        drop.EndsAt);

    private static BenefitDto Benefit(Benefit benefit) => new(
        benefit.Name,
        benefit.Type switch
        {
            BenefitType.Badge => BenefitKind.Badge,
            BenefitType.Emote => BenefitKind.Emote,
            _ => BenefitKind.GameItem,
        },
        HttpUrl(benefit.ImageUrl));

    private static DropStatus DropStatusOf(TimedDrop drop)
    {
        if (drop.IsClaimed)
            return DropStatus.Claimed;
        if (drop.Campaign.IsReward && drop.RewardStatus != RewardStatus.InProgress)
        {
            return drop.RewardStatus switch
            {
                RewardStatus.Earned => DropStatus.Earned,
                RewardStatus.Claimable => DropStatus.ClaimOnTwitch,
                RewardStatus.Locked => DropStatus.Unavailable,
                _ => DropStatus.Unknown,
            };
        }
        if (drop.CanClaim)
            return DropStatus.ReadyToClaim;
        if (drop.ClaimId is not null && !drop.Campaign.Linked)
            return DropStatus.LinkToClaim;
        if (drop.IsIgnored)
            return DropStatus.Ignored;
        return DateTimeOffset.UtcNow < drop.StartsAt ? DropStatus.Upcoming : DropStatus.Progress;
    }

    private static string HttpUrl(string url) =>
        Uri.TryCreate(url, UriKind.Absolute, out var uri) && uri.Scheme is "https" or "http" ? url : "";
}
