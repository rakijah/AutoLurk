using System.Text.Json.Nodes;
using AutoLurk.Core.Util;

namespace AutoLurk.Core.Twitch;

public sealed class GqlOperation
{
    private readonly string? _sha256;
    private readonly string? _query;
    private readonly JsonObject? _variables;

    public GqlOperation(string name, string sha256, JsonObject? variables = null)
        : this(name, sha256, null, variables)
    {
    }

    private GqlOperation(string name, string? sha256, string? query, JsonObject? variables)
    {
        Name = name;
        _sha256 = sha256;
        _query = query;
        _variables = variables;
    }

    public string Name { get; }

    public static GqlOperation FromQuery(string name, string query) => new(name, null, query, null);

    public GqlOperation WithVariables(JsonObject extra)
    {
        var merged = (JsonObject?)_variables?.DeepClone() ?? new JsonObject();
        JsonUtil.MergeInto(merged, extra);
        return new GqlOperation(Name, _sha256, _query, merged);
    }

    public JsonObject ToJson()
    {
        var json = new JsonObject { ["operationName"] = Name };
        if (_query is not null)
        {
            json["query"] = _query;
        }
        else
        {
            json["extensions"] = new JsonObject
            {
                ["persistedQuery"] = new JsonObject
                {
                    ["version"] = 1,
                    ["sha256Hash"] = _sha256,
                },
            };
        }
        if (_variables is not null)
            json["variables"] = _variables.DeepClone();
        return json;
    }
}

public static class GqlQueries
{
    public static GqlOperation GetStreamInfo { get; } = new(
        "VideoPlayerStreamInfoOverlayChannel",
        "198492e0857f6aedead9665c81c5a06d67b25b58034649687124083ff288597d");

    public static GqlOperation ClaimDrop { get; } = new(
        "DropsPage_ClaimDropRewards",
        "a455deea71bdc9015b78eb49f4acfbce8baa7ccbedd28e549bb025bd0f751930");

    public static GqlOperation Inventory { get; } = new(
        "Inventory",
        "8337eb8541b314040b0edde0c09c5c7a2783ba1960aa9edfbf3bac16d0fec404",
        new JsonObject { ["fetchRewardCampaigns"] = false });

    public static GqlOperation CurrentDrop { get; } = new(
        "DropCurrentSessionContext",
        "4d06b702d25d652afb9ef835d2a550031f1cf762b193523a92166f40ea3d142b",
        new JsonObject { ["channelLogin"] = "" });

    public static GqlOperation Campaigns { get; } = new(
        "ViewerDropsDashboard",
        "c16bb890cc8ce7647a96ee69cd313d423a378a3dedadf630a1017cde18975feb",
        new JsonObject { ["fetchRewardCampaigns"] = false });

    public static GqlOperation RewardCampaigns { get; } = Campaigns.WithVariables(new JsonObject { ["fetchRewardCampaigns"] = true });

    public static GqlOperation ChannelCampaignsProgress { get; } = new(
        "DropChannelCampaignsProgress",
        "3d9ce923899cbab5d7a8481da4e9918b1982a987bac68ac4347b5cf925a1d523");

    public static GqlOperation UsersByLogin { get; } = GqlOperation.FromQuery(
        "ChannelBadgeUsers",
        "query ChannelBadgeUsers($logins: [String!]) { users(logins: $logins) { id login displayName profileImageURL(width: 70) } }");

    public static GqlOperation ChannelOwnedCampaigns { get; } = GqlOperation.FromQuery(
        "ChannelBadgeCampaigns",
        "query ChannelBadgeCampaigns($channelIDs: [ID!]!) { channelOwnedDropCampaigns(channelIDs: $channelIDs) { "
        + "channel { id } campaigns { id name brandName status startAt endAt imageURL rewardGroups { id "
        + "progressCriteria { requirementType requirements { minutesWatched } } "
        + "rewards { id name distributionType thumbnailURL } } } } }");

    public static GqlOperation CampaignDetails { get; } = new(
        "DropCampaignDetails",
        "039277bf98f3130929262cc7c6efd9c141ca3749cb6dca442fc8ead9a53f77c1");

    public static GqlOperation AvailableDrops { get; } = new(
        "DropsHighlightService_AvailableDrops",
        "782dad0f032942260171d2d80a654f88bdd0c5a9dddc392e9bc92218a0f42d20");

    public static GqlOperation PlaybackAccessToken { get; } = new(
        "PlaybackAccessToken",
        "ed230aa1e33e07eebb8928504583da78a5173989fadfb1ac94be06a04f3cdbe9",
        new JsonObject
        {
            ["isLive"] = true,
            ["isVod"] = false,
            ["platform"] = "web",
            ["playerType"] = "site",
            ["vodID"] = "",
        });

    public static GqlOperation GameDirectory { get; } = new(
        "DirectoryPage_Game",
        "86bcceb4e8b1a51256ff8eed8bd8aae4acacf80d737efe904f84f3aeadf8cafd",
        new JsonObject
        {
            ["limit"] = 30,
            ["imageWidth"] = 50,
            ["includeCostreaming"] = false,
            ["options"] = new JsonObject
            {
                ["broadcasterLanguages"] = new JsonArray(),
                ["freeformTags"] = null,
                ["includeRestricted"] = new JsonArray("SUB_ONLY_LIVE"),
                ["recommendationsContext"] = new JsonObject { ["platform"] = "web" },
                ["sort"] = "RELEVANCE",
                ["systemFilters"] = new JsonArray(),
                ["tags"] = new JsonArray(),
                ["requestID"] = "JIRA-VXP-2397",
            },
            ["sortTypeIsRecency"] = false,
        });

    public static GqlOperation ChannelPointsContext { get; } = new(
        "ChannelPointsContext",
        "7fe050e3761eb2cf258d70ee1a21cbd76fa8cf3d7e7b12fc437e7029d446b5e3");

    public static GqlOperation ClaimCommunityPoints { get; } = new(
        "ClaimCommunityPoints",
        "46aaeebe02c99afdf4fc97c7c0cba964124bf6b0af229395f1f6d1feed05b3d0");

    public static GqlOperation JoinRaid { get; } = new(
        "JoinRaid",
        "c6a332a86d1087fbbb1a8623aa01bd1313d2386e7c63be60fdb2d1901f01a4ae");

    public static GqlOperation WatchStreakSettings { get; } = GqlOperation.FromQuery(
        "WatchStreakSettings",
        "query WatchStreakSettings($channelID: ID!) { channelViewerMilestoneSettings(channelID: $channelID) { id isWatchStreakOptOut } }");

    public static GqlOperation WatchStreaks { get; } = GqlOperation.FromQuery(
        "WatchStreaks",
        "query WatchStreaks { batchGetWatchStreaks(filter: ALL) { channel { id } value achievedAt } }");

    public static GqlOperation StreamStarts { get; } = GqlOperation.FromQuery(
        "StreamStarts",
        "query StreamStarts($ids: [ID!]) { users(ids: $ids) { id stream { id createdAt } } }");

    public static GqlOperation DropSession { get; } = GqlOperation.FromQuery(
        "DropSession",
        "query DropSession($channelID: ID!) { currentUser { dropCurrentSession(channelID: $channelID) { dropID currentMinutesWatched channel { id name displayName } } } }");

    public static GqlOperation UsersById { get; } = GqlOperation.FromQuery(
        "UsersById",
        "query UsersById($ids: [ID!]) { users(ids: $ids) { id login displayName profileImageURL(width: 70) } }");

    public static GqlOperation SearchCategories { get; } = GqlOperation.FromQuery(
        "SearchCategories",
        "query SearchCategories($query: String!) { searchCategories(query: $query, first: 10) { edges { node { id name displayName boxArtURL(width: 52, height: 72) } } } }");

    public static GqlOperation NotificationsDelete { get; } = new(
        "OnsiteNotifications_DeleteNotification",
        "13d463c831f28ffe17dccf55b3148ed8b3edbbd0ebadd56352f1ff0160616816");
}
