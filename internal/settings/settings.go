// Package settings holds the settings of one account.
package settings

import (
	"encoding/json/v2"
	"slices"
	"time"

	"github.com/rakijah/autolurk/internal/store"
)

type PriorityMode string

const (
	PriorityOnly         PriorityMode = "priorityOnly"
	EndingSoonest        PriorityMode = "endingSoonest"
	LowAvailabilityFirst PriorityMode = "lowAvailabilityFirst"
)

func (m PriorityMode) Valid() bool {
	return m == PriorityOnly || m == EndingSoonest || m == LowAvailabilityFirst
}

const (
	DefaultSearchInterval = 5
	MinSearchInterval     = 1
	MaxSearchInterval     = 60
	DefaultCampaignUpdate = 60
	MinCampaignUpdate     = 10
	MaxCampaignUpdate     = 360
	DefaultStallTimeout   = 6
	MinStallTimeout       = 3
	MaxStallTimeout       = 30
)

// Settings are the settings of one account. Exclude, IgnoredCampaigns and IgnoredDrops are sorted.
type Settings struct {
	MineBadges          bool                   `json:"mineBadges"`
	MineEmotes          bool                   `json:"mineEmotes"`
	MineGameItems       bool                   `json:"mineGameItems"`
	AvailableDropsCheck bool                   `json:"availableDropsCheck"`
	PriorityMode        PriorityMode           `json:"priorityMode"`
	Priority            []string               `json:"priority"`
	Exclude             []string               `json:"exclude"`
	PinnedCampaign      string                 `json:"pinnedCampaign,omitzero"`
	IgnoredCampaigns    []string               `json:"ignoredCampaigns"`
	IgnoredDrops        []string               `json:"ignoredDrops"`
	Paused              bool                   `json:"paused"`
	BadgeChannels       []ChannelEntry         `json:"badgeChannels"`
	PointsChannels      []PointsChannelOptions `json:"pointsChannels"`
	// How often live channels are searched for drops that rank higher than the current one.
	SearchIntervalMinutes int `json:"searchIntervalMinutes"`
	// How often campaigns, drop progress and claims are updated.
	CampaignUpdateMinutes int `json:"campaignUpdateMinutes"`
	// How long a drop may not progress before another channel is tried.
	StallTimeoutMinutes int `json:"stallTimeoutMinutes"`
	// Add followed channels to the channel badges when they have a watch badge.
	FollowedBadges bool `json:"followedBadges"`
	// Badges that had their channel on the channel badges list. They don't add it again.
	SeenBadges []SeenBadge `json:"seenBadges"`
}

func Default() *Settings {
	return &Settings{
		MineBadges:            true,
		MineEmotes:            true,
		MineGameItems:         true,
		PriorityMode:          EndingSoonest,
		SearchIntervalMinutes: DefaultSearchInterval,
		CampaignUpdateMinutes: DefaultCampaignUpdate,
		StallTimeoutMinutes:   DefaultStallTimeout,
	}
}

// Load reads the settings file. A missing or invalid file gives the defaults.
func Load(path string) (*Settings, error) {
	s, err := store.LoadJSON(path, Default)
	if !s.PriorityMode.Valid() {
		s.PriorityMode = EndingSoonest
	}
	s.Exclude = SortedSet(s.Exclude)
	s.IgnoredCampaigns = SortedSet(s.IgnoredCampaigns)
	s.IgnoredDrops = SortedSet(s.IgnoredDrops)
	return s, err
}

func (s *Settings) Save(path string) error { return store.WriteJSON(path, s) }

// PointsOptions returns the options of a channel, or the defaults if it isn't listed.
func (s *Settings) PointsOptions(id int64) PointsChannelOptions {
	for _, c := range s.PointsChannels {
		if c.ID == id {
			return c
		}
	}
	return NewPointsChannelOptions(ChannelEntry{ID: id})
}

func minutes(value, lo, hi int) time.Duration {
	return time.Duration(min(max(value, lo), hi)) * time.Minute
}

func (s *Settings) SearchInterval() time.Duration {
	return minutes(s.SearchIntervalMinutes, MinSearchInterval, MaxSearchInterval)
}

func (s *Settings) CampaignUpdateInterval() time.Duration {
	return minutes(s.CampaignUpdateMinutes, MinCampaignUpdate, MaxCampaignUpdate)
}

func (s *Settings) StallTimeout() time.Duration {
	return minutes(s.StallTimeoutMinutes, MinStallTimeout, MaxStallTimeout)
}

// ChannelEntry is a Twitch channel, kept by its ID. Login, name and avatar are what Twitch reported last.
type ChannelEntry struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name,omitzero"`
	AvatarURL string `json:"avatarUrl,omitzero"`
}

// Update applies what Twitch reports and returns true if anything changed.
func (e *ChannelEntry) Update(login, name, avatarURL string) bool {
	if login == e.Login && name == e.Name && (avatarURL == "" || avatarURL == e.AvatarURL) {
		return false
	}
	e.Login = login
	e.Name = name
	if avatarURL != "" {
		e.AvatarURL = avatarURL
	}
	return true
}

// SeenBadge is the badge campaign of a channel.
type SeenBadge struct {
	CampaignID string    `json:"campaignId"`
	ChannelID  int64     `json:"channelId"`
	EndsAt     time.Time `json:"endsAt,omitzero"`
}

func (s *Settings) HasSeenBadge(campaignID string) bool {
	return slices.ContainsFunc(s.SeenBadges, func(b SeenBadge) bool { return b.CampaignID == campaignID })
}

// AddSeenBadge adds or updates the badge and returns true if it was missing.
func (s *Settings) AddSeenBadge(badge SeenBadge) bool {
	i := slices.IndexFunc(s.SeenBadges, func(b SeenBadge) bool { return b.CampaignID == badge.CampaignID })
	if i >= 0 {
		s.SeenBadges[i] = badge
		return false
	}
	s.SeenBadges = append(s.SeenBadges, badge)
	return true
}

// BadgeEnd returns when the last seen badge of the channel ends. It returns false if none was seen or an end is unknown.
func (s *Settings) BadgeEnd(channelID int64) (time.Time, bool) {
	var end time.Time
	for _, b := range s.SeenBadges {
		if b.ChannelID != channelID {
			continue
		}
		if b.EndsAt.IsZero() {
			return time.Time{}, false
		}
		if b.EndsAt.After(end) {
			end = b.EndsAt
		}
	}
	return end, !end.IsZero()
}

// DropEndedBadges forgets the badges that ended.
func (s *Settings) DropEndedBadges(now time.Time) {
	s.SeenBadges = slices.DeleteFunc(s.SeenBadges, func(b SeenBadge) bool { return !b.EndsAt.IsZero() && b.EndsAt.Before(now) })
}

// ForgetSeenBadges lets the badges of the channel add it to the channel badges again.
func (s *Settings) ForgetSeenBadges(channelID int64) {
	s.SeenBadges = slices.DeleteFunc(s.SeenBadges, func(b SeenBadge) bool { return b.ChannelID == channelID })
}

// PointsChannelOptions is a channel on the channel points list.
type PointsChannelOptions struct {
	ChannelEntry
	Points bool `json:"points"`
	Streak bool `json:"streak"`
	// Add the channel to the channel badges when it has a watch badge.
	Badge bool `json:"badge"`
}

func NewPointsChannelOptions(entry ChannelEntry) PointsChannelOptions {
	return PointsChannelOptions{ChannelEntry: entry, Points: true, Streak: true, Badge: true}
}

// UnmarshalJSON defaults missing options to true.
func (o *PointsChannelOptions) UnmarshalJSON(data []byte) error {
	type plain PointsChannelOptions
	v := plain(NewPointsChannelOptions(ChannelEntry{}))
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*o = PointsChannelOptions(v)
	return nil
}

// SortedSet sorts the values and removes duplicates.
func SortedSet(values []string) []string {
	out := slices.Clone(values)
	slices.Sort(out)
	return slices.Compact(out)
}

// Contains reports whether the sorted set has the value.
func Contains(set []string, value string) bool {
	_, found := slices.BinarySearch(set, value)
	return found
}

// Add adds the value to the sorted set and returns true if it was missing.
func Add(set *[]string, value string) bool {
	i, found := slices.BinarySearch(*set, value)
	if found {
		return false
	}
	*set = slices.Insert(*set, i, value)
	return true
}

// Remove removes the value from the sorted set and returns true if it was there.
func Remove(set *[]string, value string) bool {
	i, found := slices.BinarySearch(*set, value)
	if !found {
		return false
	}
	*set = slices.Delete(*set, i, i+1)
	return true
}
