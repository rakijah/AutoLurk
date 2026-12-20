using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using AutoLurk.Core.Mining;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Models;

public sealed partial class DropsCampaign
{
    private readonly bool _valid;
    private readonly Dictionary<string, TimedDrop> _dropsById = [];

    internal DropsCampaign(Miner miner, JsonNode data, IReadOnlyDictionary<string, DateTimeOffset> claimedBenefits)
    {
        Miner = miner;
        Id = data.Str("id");
        Name = data.Str("name");
        Game = new Game(data["game"]!);
        Linked = data["self"].Bool("isAccountConnected");
        LinkUrl = data.Str("accountLinkURL");
        ImageUrl = DimensionsRegex().Replace(data["game"].Str("boxArtURL"), "");
        StartsAt = data.Time("startAt");
        EndsAt = data.Time("endAt");
        _valid = data.Str("status") != "EXPIRED";
        IsReward = data.Bool("isReward");
        IsChannelBadge = data.Bool("isChannelBadge");
        var allow = data["allow"];
        AllowedChannels = allow?["channels"] is JsonArray { Count: > 0 } channels
            && (allow["isEnabled"] is null || allow.Bool("isEnabled"))
                ? channels.OfType<JsonObject>().Select(c => Channel.FromAcl(miner, c)).ToList()
                : [];
        foreach (var dropData in data["timeBasedDrops"].Objects())
        {
            var drop = new TimedDrop(this, dropData, claimedBenefits);
            _dropsById[drop.Id] = drop;
            Drops.Add(drop);
        }
        HasBadgeOrEmote = Drops.Any(d => d.Benefits.Any(b => b.IsBadgeOrEmote));
        NeedsLink = Drops.Any(d => d.Benefits.Any(b => !b.IsBadgeOrEmote));
    }

    internal Miner Miner { get; }
    public string Id { get; }
    public string Name { get; }
    public Game Game { get; }
    public bool Linked { get; }
    public string LinkUrl { get; }
    public string ImageUrl { get; }
    public DateTimeOffset StartsAt { get; }
    public DateTimeOffset EndsAt { get; }
    public IReadOnlyList<Channel> AllowedChannels { get; }
    public List<TimedDrop> Drops { get; } = [];
    public bool HasBadgeOrEmote { get; }
    public bool NeedsLink { get; }
    public bool IsReward { get; }

    /// <summary>A badge set up by a streamer, earned by watching their channel whatever they stream.</summary>
    public bool IsChannelBadge { get; }

    public IEnumerable<DateTimeOffset> TimeTriggers =>
        new[] { StartsAt, EndsAt }.Concat(Drops.SelectMany(d => new[] { d.StartsAt, d.EndsAt })).Distinct();

    public bool Active => _valid && StartsAt <= DateTimeOffset.UtcNow && DateTimeOffset.UtcNow < EndsAt;
    public bool Upcoming => _valid && DateTimeOffset.UtcNow < StartsAt;
    public bool Expired => !_valid || EndsAt <= DateTimeOffset.UtcNow;
    public int TotalDrops => Drops.Count;
    public bool Eligible => Drops.Any(d => d.Wanted);
    public bool Prioritized => Miner.Settings.Priority.Contains(Game.Name) || IsPinned || IsChannelBadge;
    public bool IsPinned => Miner.Settings.PinnedCampaign == Id;
    public bool IsIgnored => Miner.Settings.IgnoredCampaigns.Contains(Id);

    public bool CanPin
    {
        get
        {
            var now = DateTimeOffset.UtcNow;
            return Active && !IsIgnored && Drops.Any(d =>
                !d.IsClaimed
                && !d.IsIgnored
                && d.RequiredMinutes > 0
                && d.EndsAt > now
                && (!IsReward || d.RewardStatus == RewardStatus.InProgress)
                && d.Benefits.Any(b => b.IsBadgeOrEmote || Linked));
        }
    }
    public bool Finished => Drops.All(d => d.IsClaimed || d.RequiredMinutes <= 0);
    public int ClaimedDrops => Drops.Count(d => d.IsClaimed);
    public int RequiredMinutes => Drops.Select(d => d.TotalRequiredMinutes).DefaultIfEmpty(0).Max();
    public int RemainingMinutes => Drops.Select(d => d.TotalRemainingMinutes).DefaultIfEmpty(0).Max();
    public double Progress => TotalDrops == 0 ? 0 : Drops.Sum(d => d.Progress) / TotalDrops;
    public double Availability => Drops.Select(d => d.Availability).DefaultIfEmpty(double.PositiveInfinity).Min();

    public TimedDrop? FirstDrop =>
        Drops.Where(d => d.CanEarn()).OrderBy(d => d.RemainingMinutes).FirstOrDefault();

    public TimedDrop? GetDrop(string id) => _dropsById.GetValueOrDefault(id);

    internal HashSet<string> PreconditionsChain() =>
        Drops.Where(d => !d.IsClaimed).SelectMany(d => d.PreconditionDrops).ToHashSet();

    internal void UpdateRealMinutes(int delta)
    {
        foreach (var drop in Drops)
            drop.UpdateRealMinutes(delta);
        FirstDrop?.Display();
    }

    internal static JsonObject? FromChannelBadgeCampaign(JsonObject campaign, JsonObject channel)
    {
        if (campaign.Str("brandName") != "CREATOR_LED_BADGE_CAMPAIGN" || campaign.Str("status") is not ("ACTIVE" or "UPCOMING"))
            return null;
        var startsAt = campaign.Str("startAt");
        var endsAt = campaign.Str("endAt");
        var drops = new JsonArray();
        foreach (var group in campaign["rewardGroups"].Objects())
        {
            var criteria = group["progressCriteria"];
            var minutes = criteria?["requirements"].Int("minutesWatched") ?? 0;
            if (criteria.Str("requirementType") != "WATCH" || minutes <= 0)
                continue;
            var rewards = group["rewards"].Objects().ToList();
            drops.Add((JsonNode)new JsonObject
            {
                ["id"] = group.Str("id"),
                ["name"] = string.Join(", ", rewards.Select(r => r.Str("name"))),
                ["startAt"] = startsAt,
                ["endAt"] = endsAt,
                ["requiredMinutesWatched"] = minutes,
                ["benefitEdges"] = new JsonArray(rewards.Select(r => (JsonNode)new JsonObject
                {
                    ["benefit"] = new JsonObject
                    {
                        ["id"] = r.Str("id"),
                        ["name"] = r.Str("name"),
                        ["imageAssetURL"] = r.Str("thumbnailURL"),
                        ["distributionType"] = r.Str("distributionType"),
                    },
                }).ToArray()),
            });
        }
        if (drops.Count == 0)
            return null;
        var name = channel.StrOrNull("displayName") ?? channel.Str("login");
        return new JsonObject
        {
            ["id"] = campaign.Str("id"),
            ["name"] = campaign.Str("name"),
            ["isReward"] = true,
            ["isChannelBadge"] = true,
            ["status"] = campaign.Str("status"),
            ["startAt"] = startsAt,
            ["endAt"] = endsAt,
            ["accountLinkURL"] = $"https://www.twitch.tv/{channel.Str("login")}",
            ["self"] = new JsonObject { ["isAccountConnected"] = true },
            // Negative, so it can't collide with a real game ID.
            ["game"] = new JsonObject
            {
                ["id"] = (-channel.Long("id")).ToString(),
                ["name"] = $"{name} channel badge",
                ["boxArtURL"] = campaign.Str("imageURL"),
            },
            ["allow"] = new JsonObject
            {
                ["channels"] = new JsonArray(new JsonObject
                {
                    ["id"] = channel.Str("id"),
                    ["name"] = channel.Str("login"),
                    ["displayName"] = name,
                }),
            },
            ["timeBasedDrops"] = drops,
        };
    }

    internal static JsonObject? FromRewardCampaign(JsonObject reward)
    {
        if (!reward.Bool("isSitewide") || reward["game"] is JsonObject)
            return null;
        var startsAt = reward.Str("startsAt");
        var endsAt = reward.Str("endsAt");
        var drops = new JsonArray();
        foreach (var group in reward["rewardGroups"].Objects())
        {
            var requirements = group["unlockRequirements"];
            if (requirements.Int("minuteWatchedGoal") <= 0
                || requirements.Int("subsGoal") > 0
                || requirements.Int("turboSubsGoal") > 0
                || requirements.Int("eventTriggerGoal") > 0)
                continue;
            var rewards = group["rewards"].Objects().ToList();
            drops.Add((JsonNode)new JsonObject
            {
                ["id"] = group.Str("id"),
                ["name"] = string.Join(", ", rewards.Select(r => r.Str("name"))),
                ["startAt"] = startsAt,
                ["endAt"] = rewards.Select(r => r.StrOrNull("earnableUntil")).FirstOrDefault(e => e is not null) ?? endsAt,
                ["requiredMinutesWatched"] = requirements.Int("minuteWatchedGoal"),
                ["benefitEdges"] = new JsonArray(rewards.Select(r => (JsonNode)new JsonObject
                {
                    ["benefit"] = new JsonObject
                    {
                        ["id"] = r.Str("id"),
                        ["name"] = r.Str("name"),
                        ["imageAssetURL"] = r["thumbnailImage"].Str("image1xURL"),
                        ["distributionType"] = "BADGE",
                    },
                }).ToArray()),
            });
        }
        if (drops.Count == 0)
            return null;
        return new JsonObject
        {
            ["id"] = reward.Str("id"),
            ["name"] = reward.Str("name"),
            ["isReward"] = true,
            ["status"] = "ACTIVE",
            ["startAt"] = startsAt,
            ["endAt"] = endsAt,
            ["accountLinkURL"] = reward.StrOrNull("aboutURL") ?? "",
            ["self"] = new JsonObject { ["isAccountConnected"] = true },
            ["game"] = new JsonObject
            {
                ["id"] = Game.JustChattingId.ToString(),
                ["name"] = "Just Chatting",
                ["slug"] = "just-chatting",
                ["boxArtURL"] = reward["image"].Str("image1xURL"),
            },
            ["timeBasedDrops"] = drops,
        };
    }

    internal bool BaseCanEarn(Channel? channel = null, bool ignoreChannelStatus = false) =>
        Eligible
        && Active
        && (channel is null
            || ((AllowedChannels.Count == 0 || AllowedChannels.Contains(channel))
                && (ignoreChannelStatus
                    || (channel.Game is not null && channel.Game.Equals(Game))
                    || Game.IsSpecial
                    || IsChannelBadge)));

    public bool CanEarn(Channel? channel = null, bool ignoreChannelStatus = false) =>
        BaseCanEarn(channel, ignoreChannelStatus) && Drops.Any(d => d.BaseCanEarn());

    public bool CanFinish =>
        Eligible
        && _valid
        && StartsAt <= DateTimeOffset.UtcNow
        && EndsAt > DateTimeOffset.UtcNow
        && Drops.Any(d => d.CanFinish());

    public bool CanEarnWithin(DateTimeOffset stamp) =>
        Eligible
        && _valid
        && EndsAt > DateTimeOffset.UtcNow
        && StartsAt < stamp
        && Drops.Any(d => d.CanEarnWithin(stamp));

    internal void BumpMinutes(Channel channel)
    {
        var limitReached = Drops.Select(d => d.BumpMinutes(channel)).ToList().Any(reached => reached);
        if (limitReached)
        {
            Miner.Log($"At least one of the drops in campaign \"{Name} ({Game.Name})\" has reached the maximum extra minutes limit!");
            Miner.ChangeState(MinerState.ChannelSwitch);
        }
        FirstDrop?.Display();
    }

    public override string ToString() => $"{Game.Name}, {Name}, {ClaimedDrops}/{TotalDrops}";

    [GeneratedRegex(@"-\d+x\d+(?=\.(?:jpg|png|gif)$)", RegexOptions.IgnoreCase)]
    private static partial Regex DimensionsRegex();
}
