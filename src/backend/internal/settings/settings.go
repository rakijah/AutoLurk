// Package settings holds the settings of the accounts.
package settings

import (
	"cmp"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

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

// MaxIdleTags is limited because each tag can take a request per category.
const MaxIdleTags = 5

// Languages are the stream languages Twitch can filter by. It rejects requests with other ones.
var Languages = []string{
	"AR", "ASL", "BG", "CA", "CS", "DA", "DE", "EL", "EN", "ES", "FI", "FR", "HI", "HU", "ID", "IT", "JA", "KO", "MS", "NL",
	"NO", "PL", "PT", "RO", "RU", "SK", "SV", "TH", "TL", "TR", "UK", "VI", "ZH", "ZH_HK", "OTHER",
}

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
	// Add followed channels to the channel badges when they have a watch badge.
	FollowedBadges bool `json:"followedBadges"`
	// Badges that had their channel on the channel badges list or were skipped while idle. They don't add it again and
	// aren't watched while idle.
	SeenBadges []SeenBadge `json:"seenBadges"`
	IdleBadges IdleBadges  `json:"idleBadges"`
	// Fill free points slots with followed and recommended channels.
	IdlePoints bool `json:"idlePoints"`
	// Badges that were started while idle, to continue them later.
	StartedBadges []StartedBadge `json:"startedBadges"`
}

// StartedBadge is a channel badge with some of its minutes watched.
type StartedBadge struct {
	CampaignID string       `json:"campaignId"`
	Channel    ChannelEntry `json:"channel"`
	EndsAt     time.Time    `json:"endsAt"`
}

// AddStartedBadge returns true if the badge was missing.
func (s *Settings) AddStartedBadge(badge StartedBadge) bool {
	if slices.ContainsFunc(s.StartedBadges, func(b StartedBadge) bool { return b.CampaignID == badge.CampaignID }) {
		return false
	}
	s.StartedBadges = append(s.StartedBadges, badge)
	return true
}

func (s *Settings) RemoveStartedBadge(campaignID string) {
	s.StartedBadges = slices.DeleteFunc(s.StartedBadges, func(b StartedBadge) bool { return b.CampaignID == campaignID })
}

// IdleBadges are the options for earning channel badges while there is no drop to mine.
type IdleBadges struct {
	Enabled bool `json:"enabled"`
	// Any language if empty.
	Languages []string `json:"languages"`
	// Any stream if empty.
	Tags []string `json:"tags"`
	// Streams need all tags instead of any of them.
	MatchAllTags bool `json:"matchAllTags"`
	// Streams with any of these tags are skipped.
	ExcludedTags []string `json:"excludedTags"`
	// In the order they are searched.
	Categories []string `json:"categories"`
	// Also search the categories Twitch recommends to the account.
	RecommendedCategories bool `json:"recommendedCategories"`
	// In the order they are searched, after the categories.
	Collections []Collection `json:"collections"`
	// Also search the collections Twitch recommends to the account.
	RecommendedCollections bool `json:"recommendedCollections"`
}

// Collection is a group of streams on Twitch across categories, like twitch.tv/directory/collection/vtuber.
type Collection struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

var slugRegex = regexp.MustCompile(`^[a-z0-9_-]{1,100}$`)

// CollectionSlug returns the slug as Twitch expects it, or "" if it can't be one.
func CollectionSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !slugRegex.MatchString(s) {
		return ""
	}
	return s
}

// Normalize removes what Twitch wouldn't accept, empty entries and duplicates.
func (b *IdleBadges) Normalize() {
	b.Languages = cleaned(b.Languages, func(l string) string {
		if l = strings.ToUpper(strings.TrimSpace(l)); slices.Contains(Languages, l) {
			return l
		}
		return ""
	})
	b.Tags = cleaned(b.Tags, CleanTag)
	b.Tags = b.Tags[:min(len(b.Tags), MaxIdleTags)]
	b.ExcludedTags = cleaned(b.ExcludedTags, CleanTag)
	b.Categories = cleaned(b.Categories, strings.TrimSpace)
	collections := []Collection{}
	for _, c := range b.Collections {
		c.Slug = CollectionSlug(c.Slug)
		c.Name = cmp.Or(strings.TrimSpace(c.Name), c.Slug)
		if c.Slug != "" && !slices.ContainsFunc(collections, func(o Collection) bool { return o.Slug == c.Slug }) {
			collections = append(collections, c)
		}
	}
	b.Collections = collections
}

// CleanTag removes the characters a stream tag can't have.
func CleanTag(tag string) string {
	return strings.Map(func(r rune) rune {
		if r == '#' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, tag)
}

func (b IdleBadges) Equal(o IdleBadges) bool {
	return b.Enabled == o.Enabled && b.MatchAllTags == o.MatchAllTags && b.RecommendedCategories == o.RecommendedCategories &&
		b.RecommendedCollections == o.RecommendedCollections && slices.Equal(b.Collections, o.Collections) &&
		slices.Equal(b.Languages, o.Languages) && slices.Equal(b.Tags, o.Tags) &&
		slices.Equal(b.ExcludedTags, o.ExcludedTags) && slices.Equal(b.Categories, o.Categories)
}

// cleaned applies clean to the values and drops empty ones and duplicates, ignoring case.
func cleaned(values []string, clean func(string) string) []string {
	out := []string{}
	for _, v := range values {
		v = clean(v)
		if v != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, v) }) {
			out = append(out, v)
		}
	}
	return out
}

func Default() *Settings {
	return &Settings{
		MineBadges:    true,
		MineEmotes:    true,
		MineGameItems: true,
		PriorityMode:  EndingSoonest,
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
	s.IdleBadges.Normalize()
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
	s.StartedBadges = slices.DeleteFunc(s.StartedBadges, func(b StartedBadge) bool { return b.EndsAt.Before(now) })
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
