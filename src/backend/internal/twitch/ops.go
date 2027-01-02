package twitch

// Vars are the variables of a GQL operation.
type Vars = map[string]any

// Op is a GQL operation, sent either as a persisted query hash or as a raw query.
type Op struct {
	Name  string
	hash  string
	query string
	vars  Vars
}

func persisted(name, hash string, vars Vars) Op { return Op{Name: name, hash: hash, vars: vars} }

func raw(name, query string) Op { return Op{Name: name, query: query} }

// With returns a copy of the operation with extra merged into its variables.
func (o Op) With(extra Vars) Op {
	merged := cloneVars(o.vars)
	mergeVars(merged, extra)
	o.vars = merged
	return o
}

func cloneVars(v Vars) Vars {
	out := make(Vars, len(v))
	for k, val := range v {
		if m, ok := val.(Vars); ok {
			val = cloneVars(m)
		}
		out[k] = val
	}
	return out
}

func mergeVars(target, source Vars) {
	for k, val := range source {
		if src, ok := val.(Vars); ok {
			if dst, ok := target[k].(Vars); ok {
				mergeVars(dst, src)
				continue
			}
			val = cloneVars(src)
		}
		target[k] = val
	}
}

type persistedQuery struct {
	Version    int    `json:"version"`
	Sha256Hash string `json:"sha256Hash"`
}

type opExtensions struct {
	PersistedQuery persistedQuery `json:"persistedQuery"`
}

type opPayload struct {
	OperationName string        `json:"operationName"`
	Query         string        `json:"query,omitempty"`
	Extensions    *opExtensions `json:"extensions,omitempty"`
	Variables     Vars          `json:"variables,omitempty"`
}

func (o Op) payload() opPayload {
	p := opPayload{OperationName: o.Name, Variables: o.vars}
	if o.query != "" {
		p.Query = o.query
	} else {
		p.Extensions = &opExtensions{PersistedQuery: persistedQuery{Version: 1, Sha256Hash: o.hash}}
	}
	return p
}

var (
	GetStreamInfo = persisted("VideoPlayerStreamInfoOverlayChannel",
		"198492e0857f6aedead9665c81c5a06d67b25b58034649687124083ff288597d", nil)

	ClaimDrop = persisted("DropsPage_ClaimDropRewards",
		"a455deea71bdc9015b78eb49f4acfbce8baa7ccbedd28e549bb025bd0f751930", nil)

	Inventory = persisted("Inventory",
		"8337eb8541b314040b0edde0c09c5c7a2783ba1960aa9edfbf3bac16d0fec404",
		Vars{"fetchRewardCampaigns": false})

	CurrentDrop = persisted("DropCurrentSessionContext",
		"4d06b702d25d652afb9ef835d2a550031f1cf762b193523a92166f40ea3d142b",
		Vars{"channelLogin": ""})

	Campaigns = persisted("ViewerDropsDashboard",
		"c16bb890cc8ce7647a96ee69cd313d423a378a3dedadf630a1017cde18975feb",
		Vars{"fetchRewardCampaigns": false})

	RewardCampaigns = Campaigns.With(Vars{"fetchRewardCampaigns": true})

	ChannelCampaignsProgress = persisted("DropChannelCampaignsProgress",
		"3d9ce923899cbab5d7a8481da4e9918b1982a987bac68ac4347b5cf925a1d523", nil)

	UsersByLogin = raw("ChannelBadgeUsers",
		"query ChannelBadgeUsers($logins: [String!]) { users(logins: $logins) { id login displayName profileImageURL(width: 70) } }")

	LiveUsers = raw("LiveUsers",
		"query LiveUsers($logins: [String!]) { users(logins: $logins) { id login displayName profileImageURL(width: 70) stream { id } } }")

	ChannelOwnedCampaigns = raw("ChannelBadgeCampaigns",
		"query ChannelBadgeCampaigns($channelIDs: [ID!]!) { channelOwnedDropCampaigns(channelIDs: $channelIDs) { "+
			"channel { id } campaigns { id name brandName status startAt endAt imageURL rewardGroups { id "+
			"progressCriteria { requirementType requirements { minutesWatched } } "+
			"rewards { id name distributionType thumbnailURL } } } } }")

	CampaignDetails = persisted("DropCampaignDetails",
		"039277bf98f3130929262cc7c6efd9c141ca3749cb6dca442fc8ead9a53f77c1", nil)

	AvailableDrops = persisted("DropsHighlightService_AvailableDrops",
		"782dad0f032942260171d2d80a654f88bdd0c5a9dddc392e9bc92218a0f42d20", nil)

	PlaybackAccessToken = persisted("PlaybackAccessToken",
		"ed230aa1e33e07eebb8928504583da78a5173989fadfb1ac94be06a04f3cdbe9",
		Vars{
			"isLive":     true,
			"isVod":      false,
			"platform":   "web",
			"playerType": "site",
			"vodID":      "",
		})

	GameDirectory = persisted("DirectoryPage_Game",
		"86bcceb4e8b1a51256ff8eed8bd8aae4acacf80d737efe904f84f3aeadf8cafd",
		Vars{
			"limit":              30,
			"imageWidth":         50,
			"includeCostreaming": false,
			"options": Vars{
				"broadcasterLanguages":   []string{},
				"freeformTags":           nil,
				"includeRestricted":      []string{"SUB_ONLY_LIVE"},
				"recommendationsContext": Vars{"platform": "web"},
				"sort":                   "RELEVANCE",
				"systemFilters":          []string{},
				"tags":                   []string{},
				"requestID":              "JIRA-VXP-2397",
			},
			"sortTypeIsRecency": false,
		})

	ChannelPointsContext = persisted("ChannelPointsContext",
		"7fe050e3761eb2cf258d70ee1a21cbd76fa8cf3d7e7b12fc437e7029d446b5e3", nil)

	ClaimCommunityPoints = persisted("ClaimCommunityPoints",
		"46aaeebe02c99afdf4fc97c7c0cba964124bf6b0af229395f1f6d1feed05b3d0", nil)

	JoinRaid = persisted("JoinRaid",
		"c6a332a86d1087fbbb1a8623aa01bd1313d2386e7c63be60fdb2d1901f01a4ae", nil)

	WatchStreakSettings = raw("WatchStreakSettings",
		"query WatchStreakSettings($channelID: ID!) { channelViewerMilestoneSettings(channelID: $channelID) { id isWatchStreakOptOut } }")

	WatchStreaks = raw("WatchStreaks",
		"query WatchStreaks { batchGetWatchStreaks(filter: ALL) { channel { id } value achievedAt } }")

	// SendEvents reports what the player did. Twitch answers 204 but ignores the events if repository or encoding is missing.
	SendEvents = raw("SendEvents",
		"mutation SendEvents($input: SendSpadeEventsInput!) { sendSpadeEvents(input: $input) { statusCode } }").
		With(Vars{"input": Vars{"repository": "twilight", "encoding": "GZIP_B64"}})

	StreamStarts = raw("StreamStarts",
		"query StreamStarts($ids: [ID!]) { users(ids: $ids) { id stream { id createdAt } } }")

	StreamTags = raw("StreamTags",
		"query StreamTags($ids: [ID!]) { users(ids: $ids) { id stream { id freeformTags { name } } } }")

	DropSession = raw("DropSession",
		"query DropSession($channelID: ID!) { currentUser { dropCurrentSession(channelID: $channelID) { dropID currentMinutesWatched channel { id name displayName } } } }")

	UsersByID = raw("UsersById",
		"query UsersById($ids: [ID!]) { users(ids: $ids) { id login displayName profileImageURL(width: 70) } }")

	FollowedChannels = raw("FollowedChannels",
		"query FollowedChannels($after: Cursor) { currentUser { follows(first: 100, after: $after) { "+
			"edges { cursor node { id login displayName profileImageURL(width: 70) } } pageInfo { hasNextPage } } } }")

	SideNav = raw("SideNavChannels",
		"query SideNavChannels($input: SideNavInput!) { sideNav(input: $input) { sections { edges { node { id content { edges { node { "+
			"... on Stream { game { id name } broadcaster { id login displayName profileImageURL(width: 70) } } "+
			"... on User { id login displayName profileImageURL(width: 70) } } } } } } } } }").
		With(Vars{"input": Vars{"followSortOrder": "RECS", "recommendationContext": Vars{"platform": "web"}}})

	// RecommendedCategories needs a login to be sorted for the account. Twitch returns at most 100.
	RecommendedCategories = raw("RecommendedCategories",
		"query RecommendedCategories($options: GameOptions) { games(first: 100, options: $options) { edges { node { id name } } } }").
		With(Vars{"options": Vars{"sort": "RELEVANCE", "recommendationsContext": Vars{"platform": "web"}}})

	// RecommendedStreams needs a login to be sorted for the account.
	RecommendedStreams = raw("RecommendedStreams",
		"query RecommendedStreams($category: String!, $options: GameStreamOptions) { game(name: $category) { "+
			"streams(first: 30, options: $options) { edges { node { freeformTags { name } "+
			"broadcaster { id login displayName profileImageURL(width: 70) } } } } } }").
		With(Vars{"options": Vars{
			"sort":                   "RELEVANCE",
			"systemFilters":          []string{"DROPS_ENABLED"},
			"recommendationsContext": Vars{"platform": "web"},
		}})

	// RecommendedCollections needs a login to be sorted for the account. The titles of the home page rows link to them.
	RecommendedCollections = raw("RecommendedCollections",
		"query RecommendedCollections { shelves(requestID: \"\", platform: \"web\", first: 30, itemsPerRow: 1, context: {platform: \"web\"}) { "+
			"edges { node { title { localizedTitleTokens { node { ... on BrowsableCollection { "+
			"slug name { fallbackLocalizedTitle } } } } } } } } }")

	Collection = raw("Collection",
		"query Collection($slug: String!) { browsableCollection(input: {slug: $slug}) { slug name { fallbackLocalizedTitle } } }")

	// CollectionStreams needs a login to be sorted for the account. Twitch returns at most 100.
	CollectionStreams = raw("CollectionStreams",
		"query CollectionStreams($slug: String!, $options: BrowsableCollectionStreamsOptions) { browsableCollection(input: {slug: $slug}) { "+
			"streams(first: 100, options: $options) { edges { node { game { id name } freeformTags { name } "+
			"broadcaster { id login displayName profileImageURL(width: 70) broadcastSettings { language } } } } } } }").
		With(Vars{"options": Vars{"recommendationsContext": Vars{"platform": "web"}}})

	SearchCategories = raw("SearchCategories",
		"query SearchCategories($query: String!) { searchCategories(query: $query, first: 10) { edges { node { id name displayName boxArtURL(width: 52, height: 72) } } } }")

	SearchTags = raw("SearchTags",
		"query SearchTags($query: String!) { searchFreeformTags(userQuery: $query, first: 10) { edges { node { tagName } } } }")

	NotificationsDelete = persisted("OnsiteNotifications_DeleteNotification",
		"13d463c831f28ffe17dccf55b3148ed8b3edbbd0ebadd56352f1ff0160616816", nil)
)
