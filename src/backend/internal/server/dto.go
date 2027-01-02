package server

import (
	"encoding/json/v2"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/rakijah/autolurk/internal/alerts"
	"github.com/rakijah/autolurk/internal/miner"
	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
)

const (
	maxListedChannels  = 30
	claimGracePeriod   = 24 * time.Hour
	twitchInventoryURL = "https://www.twitch.tv/drops/inventory"
)

type statusDTO struct {
	State             miner.Activity    `json:"state"`
	Status            string            `json:"status"`
	Paused            bool              `json:"paused"`
	LastUpdated       *time.Time        `json:"lastUpdated"`
	Error             *string           `json:"error"`
	Login             loginDTO          `json:"login"`
	Progress          *progressDTO      `json:"progress"`
	Pinned            *pinDTO           `json:"pinned"`
	Channels          []channelDTO      `json:"channels"`
	Watching          []channelDTO      `json:"watching"`
	PointsChannels    []channelDTO      `json:"pointsChannels"`
	Outside           []outsideWatchDTO `json:"outside"`
	DropPausedOutside bool              `json:"dropPausedOutside"`
	SearchingBadge    bool              `json:"searchingBadge"`
	IdleTimer         bool              `json:"idleTimer"`
	IdlePointsTimer   bool              `json:"idlePointsTimer"`
	Websockets        []websocketDTO    `json:"websockets"`
	InventoryRevision int               `json:"inventoryRevision"`
	HistoryRevision   int               `json:"historyRevision"`
	LogRevision       int               `json:"logRevision"`
	PointsRevision    int               `json:"pointsRevision"`
}

type outsideWatchDTO struct {
	ChannelID    int64             `json:"channelId"`
	Login        string            `json:"login"`
	Name         string            `json:"name"`
	Kind         miner.OutsideKind `json:"kind"`
	NoPoints     bool              `json:"noPoints"`
	AvatarURL    *string           `json:"avatarUrl"`
	Channel      *channelDTO       `json:"channel"`
	InPointsList bool              `json:"inPointsList"`
}

type loginDTO struct {
	Status       string     `json:"status"`
	LoggedIn     bool       `json:"loggedIn"`
	Username     *string    `json:"username"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	AuthorizeURL *string    `json:"authorizeUrl"`
}

type progressDTO struct {
	CampaignID               string       `json:"campaignId"`
	DropID                   string       `json:"dropId"`
	Game                     string       `json:"game"`
	Campaign                 string       `json:"campaign"`
	ImageURL                 string       `json:"imageUrl"`
	CampaignProgress         float64      `json:"campaignProgress"`
	ClaimedDrops             int          `json:"claimedDrops"`
	TotalDrops               int          `json:"totalDrops"`
	CampaignRemainingMinutes int          `json:"campaignRemainingMinutes"`
	CampaignRequiredMinutes  int          `json:"campaignRequiredMinutes"`
	Rewards                  string       `json:"rewards"`
	Benefits                 []benefitDTO `json:"benefits"`
	DropProgress             float64      `json:"dropProgress"`
	CurrentMinutes           int          `json:"currentMinutes"`
	RequiredMinutes          int          `json:"requiredMinutes"`
	EndsAt                   time.Time    `json:"endsAt"`
	Repeats                  *repeatsDTO  `json:"repeats"`
}

// repeatsDTO counts the days of a reward that has to be watched on several days.
type repeatsDTO struct {
	Done   int        `json:"done"`
	Total  int        `json:"total"`
	NextAt *time.Time `json:"nextAt"`
}

type pinDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Game string `json:"game"`
}

type channelDTO struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Login       string             `json:"login"`
	Game        *string            `json:"game"`
	Viewers     *int               `json:"viewers"`
	Online      bool               `json:"online"`
	Pending     bool               `json:"pending"`
	Drops       bool               `json:"drops"`
	Restricted  bool               `json:"restricted"`
	Watching    bool               `json:"watching"`
	Reason      *miner.WatchReason `json:"reason"`
	Points      *int               `json:"points"`
	Streak      *miner.StreakState `json:"streak"`
	StreakCount *int               `json:"streakCount"`
	AvatarURL   *string            `json:"avatarUrl"`
}

type websocketDTO struct {
	Number int    `json:"number"`
	Status string `json:"status"`
	Topics int    `json:"topics"`
}

type campaignDTO struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Game            string              `json:"game"`
	ImageURL        string              `json:"imageUrl"`
	LinkURL         string              `json:"linkUrl"`
	Linked          bool                `json:"linked"`
	NeedsLink       bool                `json:"needsLink"`
	HasBadgeOrEmote bool                `json:"hasBadgeOrEmote"`
	IsReward        bool                `json:"isReward"`
	IsChannelBadge  bool                `json:"isChannelBadge"`
	Status          string              `json:"status"`
	StartsAt        time.Time           `json:"startsAt"`
	EndsAt          time.Time           `json:"endsAt"`
	Finished        bool                `json:"finished"`
	Excluded        bool                `json:"excluded"`
	Ignored         bool                `json:"ignored"`
	Pinned          bool                `json:"pinned"`
	CanPin          bool                `json:"canPin"`
	ChannelCount    int                 `json:"channelCount"`
	ChannelNames    []string            `json:"channelNames"`
	Channel         *campaignChannelDTO `json:"channel"`
	Drops           []dropDTO           `json:"drops"`
}

type campaignChannelDTO struct {
	Name     string `json:"name"`
	Login    string `json:"login"`
	Checked  bool   `json:"checked"`
	Online   bool   `json:"online"`
	SameGame bool   `json:"sameGame"`
}

type dropStatus string

const (
	dropProgress      dropStatus = "progress"
	dropUpcoming      dropStatus = "upcoming"
	dropReadyToClaim  dropStatus = "readyToClaim"
	dropLinkToClaim   dropStatus = "linkToClaim"
	dropClaimOnTwitch dropStatus = "claimOnTwitch"
	dropEarned        dropStatus = "earned"
	dropNextRepeat    dropStatus = "nextRepeat"
	dropClaimed       dropStatus = "claimed"
	dropUnavailable   dropStatus = "unavailable"
	dropUnknown       dropStatus = "unknown"
	dropIgnored       dropStatus = "ignored"
)

type benefitDTO struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	ImageURL string `json:"imageUrl"`
}

type dropDTO struct {
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	Benefits        []benefitDTO `json:"benefits"`
	CurrentMinutes  int          `json:"currentMinutes"`
	RequiredMinutes int          `json:"requiredMinutes"`
	Progress        float64      `json:"progress"`
	Status          dropStatus   `json:"status"`
	Ignored         bool         `json:"ignored"`
	StartsAt        time.Time    `json:"startsAt"`
	EndsAt          time.Time    `json:"endsAt"`
	Repeats         *repeatsDTO  `json:"repeats"`
}

type settingsDTO struct {
	MineBadges          bool                      `json:"mineBadges"`
	MineEmotes          bool                      `json:"mineEmotes"`
	MineGameItems       bool                      `json:"mineGameItems"`
	AvailableDropsCheck bool                      `json:"availableDropsCheck"`
	PriorityMode        settings.PriorityMode     `json:"priorityMode"`
	Priority            []string                  `json:"priority"`
	Exclude             []string                  `json:"exclude"`
	BadgeChannels       []channelEntryDTO         `json:"badgeChannels"`
	FollowedBadges      bool                      `json:"followedBadges"`
	PointsChannels      []pointsChannelOptionsDTO `json:"pointsChannels"`
	IdleBadges          settings.IdleBadges       `json:"idleBadges"`
	IdlePoints          bool                      `json:"idlePoints"`
}

// settingsUpdate is a settingsDTO as the page sends it; missing channel lists and idle badges keep the current ones.
type settingsUpdate struct {
	settingsDTO
	BadgeChannels  *[]channelEntryDTO         `json:"badgeChannels"`
	PointsChannels *[]pointsChannelOptionsDTO `json:"pointsChannels"`
	IdleBadges     *settings.IdleBadges       `json:"idleBadges"`
}

type channelEntryDTO struct {
	ID        int64   `json:"id"`
	Login     string  `json:"login"`
	Name      *string `json:"name"`
	AvatarURL *string `json:"avatarUrl"`
}

type pointsChannelOptionsDTO struct {
	channelEntryDTO
	Points bool `json:"points"`
	Streak bool `json:"streak"`
	Badge  bool `json:"badge"`
}

// UnmarshalJSON defaults missing options to true.
func (o *pointsChannelOptionsDTO) UnmarshalJSON(data []byte) error {
	type plain pointsChannelOptionsDTO
	v := plain{Points: true, Streak: true, Badge: true}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*o = pointsChannelOptionsDTO(v)
	return nil
}

type categoryDTO struct {
	Name      string  `json:"name"`
	BoxArtURL *string `json:"boxArtUrl"`
}

type settingsResponse struct {
	Settings       settingsDTO        `json:"settings"`
	Games          []categoryDTO      `json:"games"`
	BadgeChannels  []badgeChannelDTO  `json:"badgeChannels"`
	PointsChannels []pointsChannelDTO `json:"pointsChannels"`
}

type pointsChannelDTO struct {
	ID     int64  `json:"id"`
	State  string `json:"state"`
	Points *int   `json:"points"`
}

type earnedPointsDTO struct {
	Login       string    `json:"login"`
	Name        string    `json:"name"`
	Total       int       `json:"total"`
	Watching    int       `json:"watching"`
	Streaks     int       `json:"streaks"`
	Bonus       int       `json:"bonus"`
	Other       int       `json:"other"`
	StreaksKept int       `json:"streaksKept"`
	FirstEarned time.Time `json:"firstEarned"`
	LastEarned  time.Time `json:"lastEarned"`
	AvatarURL   *string   `json:"avatarUrl"`
}

// earnedPoints is what a points channel earned, as stored in points.json.
type earnedPoints struct {
	ChannelID   int64          `json:"channelId"`
	Login       string         `json:"login"`
	Name        string         `json:"name"`
	Reasons     map[string]int `json:"reasons"`
	StreaksKept int            `json:"streaksKept"`
	FirstEarned time.Time      `json:"firstEarned"`
	LastEarned  time.Time      `json:"lastEarned"`
}

type badgeChannelDTO struct {
	ID              int64      `json:"id"`
	State           string     `json:"state"`
	CurrentMinutes  int        `json:"currentMinutes"`
	RequiredMinutes int        `json:"requiredMinutes"`
	StartsAt        *time.Time `json:"startsAt"`
	EndsAt          *time.Time `json:"endsAt"`
}

// alertSettingsUpdate changes the notifications; a nil token keeps the saved one, an empty one removes it.
type alertSettingsUpdate struct {
	URL      *string       `json:"url"`
	Token    *string       `json:"token"`
	Disabled []alerts.Type `json:"disabled"`
}

type loginRequest struct {
	URL *string `json:"url"`
}

type pinRequest struct {
	ID *string `json:"id"`
}

type accountDTO struct {
	ID                string            `json:"id"`
	Username          *string           `json:"username"`
	LoggedIn          bool              `json:"loggedIn"`
	State             miner.Activity    `json:"state"`
	Status            string            `json:"status"`
	Paused            bool              `json:"paused"`
	AvatarURL         *string           `json:"avatarUrl"`
	Watching          []channelDTO      `json:"watching"`
	Outside           []outsideWatchDTO `json:"outside"`
	DropPausedOutside bool              `json:"dropPausedOutside"`
	Progress          *progressDTO      `json:"progress"`
}

type watchingRequest struct {
	Client   string `json:"client"`
	Watching []struct {
		Account  string   `json:"account"`
		Channels []string `json:"channels"`
		NoDrops  bool     `json:"noDrops"`
		NoPoints bool     `json:"noPoints"`
	} `json:"watching"`
}

type watchingDTO struct {
	Accounts []string `json:"accounts"`
}

type accountOrderRequest struct {
	IDs []string `json:"ids"`
}

type errorDTO struct {
	Message string `json:"message"`
}

type sessionDTO struct {
	PasswordSet bool `json:"passwordSet"`
	LoggedIn    bool `json:"loggedIn"`
}

type sessionTokenDTO struct {
	Token string `json:"token"`
}

type passwordRequest struct {
	Password string `json:"password"`
}

type passwordChangeRequest struct {
	Current  string `json:"current"`
	Password string `json:"password"`
}

type accountIDDTO struct {
	ID string `json:"id"`
}

type logEntry struct {
	Time    time.Time `json:"time"`
	Message string    `json:"message"`
}

type claimedDrop struct {
	ID        string    `json:"id"`
	ClaimedAt time.Time `json:"claimedAt"`
	Game      string    `json:"game"`
	Campaign  string    `json:"campaign"`
	Rewards   string    `json:"rewards"`
	ImageURL  string    `json:"imageUrl"`
}

type attentionKind int

const (
	attentionClaimReward attentionKind = iota
	attentionLinkAccount
)

type attention struct {
	kind     attentionKind
	dropID   string
	rewards  string
	campaign string
	game     string
	url      string
}

// The mappers below read miner state; call them within View or Do.

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// httpURL returns the URL if it is an absolute http(s) URL, else "".
func httpURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return raw
}

func loginOf(m *miner.Miner) loginDTO {
	s := m.Login.State()
	return loginDTO{
		Status:       s.Status,
		LoggedIn:     s.LoggedIn(),
		Username:     optString(s.Username),
		ExpiresAt:    optTime(s.ExpiresAt),
		AuthorizeURL: optString(s.AuthorizeURL),
	}
}

func progressOf(d *model.Drop) *progressDTO {
	if d == nil {
		return nil
	}
	c := d.Campaign
	return &progressDTO{
		CampaignID:               c.ID,
		DropID:                   d.ID,
		Game:                     c.Game.Name,
		Campaign:                 c.Name,
		ImageURL:                 httpURL(c.ImageURL),
		CampaignProgress:         c.Progress(),
		ClaimedDrops:             c.ClaimedDrops(),
		TotalDrops:               c.TotalDrops(),
		CampaignRemainingMinutes: max(c.RemainingMinutes(), 0),
		CampaignRequiredMinutes:  c.RequiredMinutes(),
		Rewards:                  d.RewardsText(),
		Benefits:                 benefitsOf(d),
		DropProgress:             d.Progress(),
		CurrentMinutes:           min(d.CurrentMinutes(), d.RequiredMinutes),
		RequiredMinutes:          d.RequiredMinutes,
		EndsAt:                   d.EndsAt,
		Repeats:                  repeatsOf(d),
	}
}

func repeatsOf(d *model.Drop) *repeatsDTO {
	if d.Repeats <= 1 {
		return nil
	}
	r := &repeatsDTO{Done: d.RepeatsDone, Total: d.Repeats}
	if d.RewardStatus == model.RewardWaiting && !d.RewardActive() {
		r.NextAt = optTime(d.NextRepeatAt)
	}
	return r
}

func attentionOf(m *miner.Miner) []attention {
	var out []attention
	for _, c := range slices.Concat(m.Inventory(), m.WaitingBadges()) {
		for _, d := range c.Drops {
			status := dropStatusOf(d)
			if status != dropClaimOnTwitch && (status != dropLinkToClaim || !canStillLink(d, m.Settings)) {
				continue
			}
			a := attention{
				kind: attentionClaimReward, dropID: d.ID, rewards: d.RewardsText(),
				campaign: c.Name, game: c.Game.Name, url: twitchInventoryURL,
			}
			if status == dropLinkToClaim {
				a.kind = attentionLinkAccount
				if link := httpURL(c.LinkURL); link != "" {
					a.url = link
				}
			}
			out = append(out, a)
		}
	}
	return out
}

func canStillLink(d *model.Drop, s *settings.Settings) bool {
	c := d.Campaign
	return time.Now().Before(c.EndsAt.Add(claimGracePeriod)) && !settings.Contains(s.Exclude, c.Game.Name) &&
		(s.MineGameItems || c.Prioritized())
}

func channelOf(ch *model.Channel, m *miner.Miner) channelDTO {
	dto := channelDTO{
		ID:         strconv.FormatInt(ch.ID, 10),
		Name:       ch.Name(),
		Login:      ch.Login,
		Online:     ch.Online(),
		Pending:    ch.PendingOnline(),
		Drops:      ch.DropsEnabled(),
		Restricted: ch.ACLBased,
		AvatarURL:  avatarOf(ch.Login, m),
	}
	if g := ch.Game(); g != nil {
		dto.Game = &g.Name
	}
	if v, ok := ch.Viewers(); ok {
		dto.Viewers = &v
	}
	for _, w := range m.Watched() {
		if w.Channel.ID == ch.ID {
			// If the channel is in both kinds of slots, the points slot comes last.
			dto.Watching = true
			dto.Reason = new(w.Reason)
		}
	}
	if b, ok := m.Balance(ch.ID); ok {
		dto.Points = &b
	}
	if p := m.PointsChannel(ch.ID); p != nil {
		dto.Streak = new(p.Streak)
		dto.StreakCount = p.StreakCount
	}
	return dto
}

func pointsChannelOf(id int64, m *miner.Miner) pointsChannelDTO {
	if m.UnknownPointsChannels()[id] {
		return pointsChannelDTO{ID: id, State: "notFound"}
	}
	p := m.PointsChannel(id)
	if p == nil {
		return pointsChannelDTO{ID: id, State: "notChecked"}
	}
	dto := pointsChannelDTO{ID: id, State: "offline"}
	if p.Channel.Online() {
		dto.State = "live"
	}
	if b, ok := m.Balance(id); ok {
		dto.Points = &b
	}
	return dto
}

func channelEntryOf(e settings.ChannelEntry) channelEntryDTO {
	return channelEntryDTO{ID: e.ID, Login: e.Login, Name: optString(e.Name), AvatarURL: optString(httpURL(e.AvatarURL))}
}

func categoryOf(name, boxArtURL string) categoryDTO {
	return categoryDTO{Name: name, BoxArtURL: optString(httpURL(boxArtURL))}
}

func avatarOf(login string, m *miner.Miner) *string {
	return optString(httpURL(m.Avatar(login)))
}

func earnedOf(e *earnedPoints, m *miner.Miner) earnedPointsDTO {
	total := 0
	for _, v := range e.Reasons {
		total += v
	}
	watching := e.Reasons[miner.WatchReasonCode]
	streaks := e.Reasons[miner.StreakReason]
	bonus := e.Reasons[miner.ClaimReason]
	return earnedPointsDTO{
		Login:       e.Login,
		Name:        e.Name,
		Total:       total,
		Watching:    watching,
		Streaks:     streaks,
		Bonus:       bonus,
		Other:       total - watching - streaks - bonus,
		StreaksKept: e.StreaksKept,
		FirstEarned: e.FirstEarned,
		LastEarned:  e.LastEarned,
		AvatarURL:   avatarOf(e.Login, m),
	}
}

func campaignOf(c *model.Campaign, s *settings.Settings) campaignDTO {
	channels := c.AllowedChannels
	status := "expired"
	switch {
	case c.Active():
		status = "active"
	case c.Upcoming():
		status = "upcoming"
	}
	names := []string{}
	for _, ch := range channels[:min(len(channels), maxListedChannels)] {
		names = append(names, ch.Name())
	}
	dto := campaignDTO{
		ID:              c.ID,
		Name:            c.Name,
		Game:            c.Game.Name,
		ImageURL:        httpURL(c.ImageURL),
		LinkURL:         httpURL(c.LinkURL),
		Linked:          c.Linked,
		NeedsLink:       c.NeedsLink,
		HasBadgeOrEmote: c.HasBadgeOrEmote,
		IsReward:        c.IsReward,
		IsChannelBadge:  c.IsChannelBadge,
		Status:          status,
		StartsAt:        c.StartsAt,
		EndsAt:          c.EndsAt,
		Finished:        c.Finished(),
		Excluded:        settings.Contains(s.Exclude, c.Game.Name),
		Ignored:         c.IsIgnored(),
		Pinned:          c.IsPinned(),
		CanPin:          c.CanPin(),
		ChannelCount:    len(channels),
		ChannelNames:    names,
		Drops:           []dropDTO{},
	}
	if len(channels) == 1 {
		ch := channels[0]
		g := ch.Game()
		dto.Channel = &campaignChannelDTO{
			Name: ch.Name(), Login: ch.Login, Checked: ch.StatusChecked, Online: ch.Online(),
			SameGame: c.IsChannelBadge || c.Game.IsSpecial() || (g != nil && g.ID == c.Game.ID),
		}
	}
	for _, d := range c.Drops {
		dto.Drops = append(dto.Drops, dropOf(d))
	}
	return dto
}

func badgeChannelOf(id int64, m *miner.Miner) badgeChannelDTO {
	if m.UnknownBadgeChannels()[id] {
		return badgeChannelDTO{ID: id, State: "notFound"}
	}
	var drops []*model.Drop
	for _, c := range m.Inventory() {
		if c.IsChannelBadge && len(c.AllowedChannels) > 0 && c.AllowedChannels[0].ID == id {
			drops = append(drops, c.Drops...)
		}
	}
	if len(drops) == 0 {
		state := "notChecked"
		if m.CheckedBadgeChannels()[id] {
			state = "noBadge"
			// Twitch only shows the badges of live channels.
			if end, ok := m.Settings.BadgeEnd(id); ok && end.After(time.Now()) {
				return badgeChannelDTO{ID: id, State: "offline", EndsAt: &end}
			}
			if end, ok := m.SubBadges()[id]; ok && end.After(time.Now()) {
				return badgeChannelDTO{ID: id, State: "subOnly", EndsAt: &end}
			}
		}
		return badgeChannelDTO{ID: id, State: state}
	}
	var unclaimed []*model.Drop
	for _, d := range drops {
		if !d.IsClaimed {
			unclaimed = append(unclaimed, d)
		}
	}
	d := drops[0]
	if len(unclaimed) > 0 {
		d = slices.MinFunc(unclaimed, func(a, b *model.Drop) int { return a.StartsAt.Compare(b.StartsAt) })
	}
	state := "active"
	switch {
	case d.IsClaimed:
		state = "earned"
	case d.StartsAt.After(time.Now()):
		state = "upcoming"
	}
	return badgeChannelDTO{
		ID: id, State: state, CurrentMinutes: min(d.CurrentMinutes(), d.RequiredMinutes), RequiredMinutes: d.RequiredMinutes,
		StartsAt: new(d.StartsAt), EndsAt: new(d.EndsAt),
	}
}

func dropOf(d *model.Drop) dropDTO {
	name := d.Name
	if len(d.Benefits) > 0 {
		name = d.RewardsText()
	}
	return dropDTO{
		ID:              d.ID,
		Name:            name,
		Benefits:        benefitsOf(d),
		CurrentMinutes:  min(d.CurrentMinutes(), d.RequiredMinutes),
		RequiredMinutes: d.RequiredMinutes,
		Progress:        d.Progress(),
		Status:          dropStatusOf(d),
		Ignored:         d.IsIgnored(),
		StartsAt:        d.StartsAt,
		EndsAt:          d.EndsAt,
		Repeats:         repeatsOf(d),
	}
}

func benefitsOf(d *model.Drop) []benefitDTO {
	out := []benefitDTO{}
	for _, b := range d.Benefits {
		kind := "gameItem"
		switch b.Type {
		case model.BenefitBadge:
			kind = "badge"
		case model.BenefitEmote:
			kind = "emote"
		}
		out = append(out, benefitDTO{Name: b.Name, Kind: kind, ImageURL: httpURL(b.ImageURL)})
	}
	return out
}

func dropStatusOf(d *model.Drop) dropStatus {
	if d.IsClaimed {
		return dropClaimed
	}
	if d.Campaign.IsReward && !d.RewardActive() {
		switch d.RewardStatus {
		case model.RewardEarned:
			return dropEarned
		case model.RewardWaiting:
			return dropNextRepeat
		case model.RewardClaimable:
			return dropClaimOnTwitch
		case model.RewardLocked:
			return dropUnavailable
		default:
			return dropUnknown
		}
	}
	if d.CanClaim() {
		return dropReadyToClaim
	}
	if d.ClaimID != "" && !d.Campaign.Linked {
		return dropLinkToClaim
	}
	if d.IsIgnored() {
		return dropIgnored
	}
	if time.Now().Before(d.StartsAt) {
		return dropUpcoming
	}
	return dropProgress
}
