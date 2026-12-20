using System.Text.Json.Nodes;
using AutoLurk.Core.Mining;
using AutoLurk.Core.Twitch;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Models;

public enum RewardStatus
{
    Unknown,
    Locked,
    InProgress,
    Earned,
    Claimable,
    Claimed,
}

public sealed class TimedDrop
{
    public const int MaxExtraMinutes = 15;

    internal TimedDrop(DropsCampaign campaign, JsonNode data, IReadOnlyDictionary<string, DateTimeOffset> claimedBenefits)
    {
        Campaign = campaign;
        Id = data.Str("id");
        Name = data.Str("name");
        Benefits = data["benefitEdges"].Objects().Select(edge => new Benefit(edge)).ToList();
        StartsAt = data.Time("startAt");
        EndsAt = data.Time("endAt");
        PreconditionDrops = data["preconditionDrops"].Objects().Select(d => d.Str("id")).ToList();
        RequiredMinutes = data.Int("requiredMinutesWatched");
        if (data["self"] is JsonObject self)
        {
            ClaimId = self.StrOrNull("dropInstanceID");
            IsClaimed = self.Bool("isClaimed");
            RealCurrentMinutes = self.Int("currentMinutesWatched");
        }
        else
        {
            var awarded = Benefits
                .Where(b => claimedBenefits.ContainsKey(b.Id))
                .Select(b => claimedBenefits[b.Id])
                .ToList();
            IsClaimed = awarded.Count > 0 && awarded.All(dt => StartsAt <= dt && dt < EndsAt);
        }
        if (IsClaimed)
            RealCurrentMinutes = RequiredMinutes;
        if (campaign.IsChannelBadge)
            RewardStatus = RewardStatus.InProgress;
    }

    private Miner Miner => Campaign.Miner;

    public DropsCampaign Campaign { get; }
    public string Id { get; }
    public string Name { get; }
    public IReadOnlyList<Benefit> Benefits { get; }
    public DateTimeOffset StartsAt { get; }
    public DateTimeOffset EndsAt { get; }
    public IReadOnlyList<string> PreconditionDrops { get; }
    public int RequiredMinutes { get; }
    public string? ClaimId { get; private set; }
    public bool IsClaimed { get; private set; }
    public int RealCurrentMinutes { get; private set; }
    public int ExtraCurrentMinutes { get; private set; }
    public RewardStatus RewardStatus { get; private set; }

    public int CurrentMinutes => RealCurrentMinutes + ExtraCurrentMinutes;
    public int RemainingMinutes => RequiredMinutes - CurrentMinutes;

    public int TotalRequiredMinutes =>
        RequiredMinutes + PreconditionDrops.Select(id => Campaign.GetDrop(id)?.TotalRequiredMinutes ?? 0).DefaultIfEmpty(0).Max();

    public int TotalRemainingMinutes =>
        RemainingMinutes + PreconditionDrops.Select(id => Campaign.GetDrop(id)?.TotalRemainingMinutes ?? 0).DefaultIfEmpty(0).Max();

    public double Progress =>
        CurrentMinutes <= 0 || RequiredMinutes <= 0 ? 0
        : CurrentMinutes >= RequiredMinutes ? 1
        : (double)CurrentMinutes / RequiredMinutes;

    public double Availability
    {
        get
        {
            var now = DateTimeOffset.UtcNow;
            if (RequiredMinutes > 0 && TotalRemainingMinutes > 0 && now < EndsAt)
                return (EndsAt - now).TotalMinutes / TotalRemainingMinutes;
            return double.PositiveInfinity;
        }
    }

    public bool PreconditionsMet => PreconditionDrops.All(id => Campaign.GetDrop(id)?.IsClaimed ?? true);

    public bool CanClaim =>
        ClaimId is not null
        && !IsClaimed
        && !Campaign.IsReward
        && (Campaign.Linked || (Benefits.Count > 0 && Benefits.All(b => b.IsBadgeOrEmote)))
        && DateTimeOffset.UtcNow < Campaign.EndsAt + TimeSpan.FromHours(24);

    public bool Wanted => Benefits.Any(IsWanted);

    public bool IsIgnored => Campaign.IsIgnored || Campaign.Miner.Settings.IgnoredDrops.Contains(Id);

    private bool IsWanted(Benefit benefit)
    {
        var settings = Campaign.Miner.Settings;
        var prioritized = Campaign.Prioritized;
        return benefit.Type switch
        {
            BenefitType.Badge => prioritized || settings.MineBadges,
            BenefitType.Emote => prioritized || settings.MineEmotes,
            _ => Campaign.Linked && (prioritized || settings.MineGameItems),
        };
    }

    public string RewardsText(string delimiter = ", ") => string.Join(delimiter, Benefits.Select(b => b.Name));

    private bool BaseEarnConditions() =>
        (!Campaign.IsReward || RewardStatus == RewardStatus.InProgress)
        && PreconditionsMet
        && !IsClaimed
        && !IsIgnored
        && (Benefits.Count > 0 ? Wanted : Campaign.PreconditionsChain().Contains(Id))
        && RequiredMinutes > 0
        && ExtraCurrentMinutes < MaxExtraMinutes;

    internal bool BaseCanEarn()
    {
        var now = DateTimeOffset.UtcNow;
        return BaseEarnConditions() && StartsAt <= now && now < EndsAt;
    }

    /// <summary>Started, and the watch time left, including drops it depends on, fits before it ends.</summary>
    internal bool CanFinish()
    {
        var now = DateTimeOffset.UtcNow;
        return BaseEarnConditions() && StartsAt <= now && now + TimeSpan.FromMinutes(TotalRemainingMinutes) <= EndsAt;
    }

    internal bool CanEarnWithin(DateTimeOffset stamp) =>
        BaseEarnConditions() && EndsAt > DateTimeOffset.UtcNow && StartsAt < stamp;

    public bool CanEarn(Channel? channel = null, bool ignoreChannelStatus = false) =>
        BaseCanEarn() && Campaign.BaseCanEarn(channel, ignoreChannelStatus);

    internal void UpdateClaim(string claimId) => ClaimId = claimId;

    internal void ApplyRewardProgress(JsonNode? self)
    {
        if (self is JsonObject progress)
        {
            var minutes = progress.Int("currentMinutesWatched");
            var nextEligible = progress.StrOrNull("nextEligibleAt") is { } next
                ? DateTimeOffset.Parse(next, System.Globalization.CultureInfo.InvariantCulture)
                : (DateTimeOffset?)null;
            RewardStatus = progress.StrOrNull("status") switch
            {
                "CLAIMED" or "FULFILLED" => RewardStatus.Claimed,
                "CLAIMABLE" => RewardStatus.Claimable,
                "IN_PROGRESS" when minutes >= RequiredMinutes || nextEligible > DateTimeOffset.UtcNow => RewardStatus.Earned,
                "IN_PROGRESS" => RewardStatus.InProgress,
                _ => RewardStatus.Locked,
            };
            RealCurrentMinutes = Math.Clamp(minutes, 0, RequiredMinutes);
        }
        else
        {
            // Twitch only reports progress once the viewer has started watching for a channel badge.
            RewardStatus = Campaign.IsChannelBadge ? RewardStatus.InProgress : RewardStatus.Locked;
        }
        IsClaimed = RewardStatus == RewardStatus.Claimed;
        ExtraCurrentMinutes = 0;
    }

    internal void UpdateRealMinutes(int delta)
    {
        if (RealCurrentMinutes + delta < 0)
            RealCurrentMinutes = 0;
        if (RealCurrentMinutes + delta < RequiredMinutes)
            RealCurrentMinutes += delta;
        else
            RealCurrentMinutes = RequiredMinutes;
        ExtraCurrentMinutes = 0;
    }

    internal bool BumpMinutes(Channel? channel)
    {
        if (!CanEarn(channel))
            return false;
        ExtraCurrentMinutes++;
        return ExtraCurrentMinutes >= MaxExtraMinutes;
    }

    public void UpdateMinutes(int newMinutes)
    {
        var delta = newMinutes - RealCurrentMinutes;
        if (RealCurrentMinutes + delta < 0)
            delta = -RealCurrentMinutes;
        else if (RealCurrentMinutes + delta > RequiredMinutes)
            delta = RequiredMinutes - RealCurrentMinutes;
        Campaign.UpdateRealMinutes(delta);
    }

    public void Display(bool countdown = true) => Miner.DisplayDrop(this, countdown);

    public async Task<bool> ClaimAsync(CancellationToken cancellationToken)
    {
        var result = await ClaimCoreAsync(cancellationToken);
        if (result)
        {
            IsClaimed = true;
            RealCurrentMinutes = RequiredMinutes;
            ExtraCurrentMinutes = 0;
            Miner.OnDropClaimed(this);
        }
        else
        {
            Miner.Log($"Drop claim has potentially failed! Drop ID: {Id}");
        }
        return result;
    }

    private async Task<bool> ClaimCoreAsync(CancellationToken cancellationToken)
    {
        if (IsClaimed)
            return true;
        if (!CanClaim)
            return false;
        JsonObject response;
        try
        {
            response = await Miner.Twitch.GqlAsync(
                GqlQueries.ClaimDrop.WithVariables(new JsonObject
                {
                    ["input"] = new JsonObject { ["dropInstanceID"] = ClaimId },
                }),
                cancellationToken);
        }
        catch (GqlException)
        {
            return false;
        }
        var data = response["data"];
        if (data?["errors"] is JsonArray { Count: > 0 })
            return false;
        return data?["claimDropRewards"] is JsonObject claim
            && claim.Str("status") is "ELIGIBLE_FOR_ALL" or "DROP_INSTANCE_ALREADY_CLAIMED";
    }

    public override string ToString() => $"{Name} ({RewardsText()})";
}
