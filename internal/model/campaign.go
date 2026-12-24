package model

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/rakijah/autolurk/internal/settings"
)

var dimensionsRegex = regexp.MustCompile(`(?i)-\d+x\d+(\.(?:jpg|png|gif))$`)

// Campaign is a drop campaign of the account.
type Campaign struct {
	settings *settings.Settings

	ID              string
	Name            string
	Game            Game
	Linked          bool
	LinkURL         string
	ImageURL        string
	StartsAt        time.Time
	EndsAt          time.Time
	valid           bool
	IsReward        bool
	IsChannelBadge  bool // a badge set up by a streamer, earned by watching their channel whatever they stream
	AllowedChannels []*Channel
	Drops           []*Drop
	dropsByID       map[string]*Drop
	HasBadgeOrEmote bool
	NeedsLink       bool
}

func parseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339, s) }

// NewCampaign reads a campaign. claimed holds when the account was last awarded each benefit.
func NewCampaign(s *settings.Settings, data CampaignData, claimed map[string]time.Time) (*Campaign, error) {
	if data.Game == nil {
		return nil, fmt.Errorf("campaign %s has no game", data.ID)
	}
	c := &Campaign{
		settings:       s,
		ID:             data.ID,
		Name:           data.Name,
		Game:           NewGame(*data.Game),
		LinkURL:        data.AccountLinkURL,
		ImageURL:       dimensionsRegex.ReplaceAllString(data.Game.BoxArtURL, "$1"),
		valid:          data.Status != "EXPIRED",
		IsReward:       data.IsReward,
		IsChannelBadge: data.IsChannelBadge,
		dropsByID:      map[string]*Drop{},
	}
	if data.Self != nil && data.Self.IsAccountConnected != nil {
		c.Linked = *data.Self.IsAccountConnected
	}
	var err error
	if c.StartsAt, err = parseTime(data.StartAt); err != nil {
		return nil, err
	}
	if c.EndsAt, err = parseTime(data.EndAt); err != nil {
		return nil, err
	}
	if a := data.Allow; a != nil && len(a.Channels) > 0 && (a.IsEnabled == nil || *a.IsEnabled) {
		for _, ch := range a.Channels {
			c.AllowedChannels = append(c.AllowedChannels, ACLChannel(ch))
		}
	}
	for _, dd := range data.TimeBasedDrops {
		d, err := newDrop(c, dd, claimed)
		if err != nil {
			return nil, err
		}
		c.dropsByID[d.ID] = d
		c.Drops = append(c.Drops, d)
	}
	for _, d := range c.Drops {
		for _, b := range d.Benefits {
			if b.IsBadgeOrEmote() {
				c.HasBadgeOrEmote = true
			} else {
				c.NeedsLink = true
			}
		}
	}
	return c, nil
}

func (c *Campaign) Settings() *settings.Settings { return c.settings }

// TimeTriggers are the times at which the campaign or one of its drops starts or ends.
func (c *Campaign) TimeTriggers() []time.Time {
	out := []time.Time{c.StartsAt, c.EndsAt}
	for _, d := range c.Drops {
		out = append(out, d.StartsAt, d.EndsAt)
	}
	return out
}

func (c *Campaign) Active() bool {
	now := time.Now()
	return c.valid && !c.StartsAt.After(now) && now.Before(c.EndsAt)
}

func (c *Campaign) Upcoming() bool { return c.valid && time.Now().Before(c.StartsAt) }

func (c *Campaign) Expired() bool { return !c.valid || !c.EndsAt.After(time.Now()) }

func (c *Campaign) TotalDrops() int { return len(c.Drops) }

func (c *Campaign) Eligible() bool {
	return slices.ContainsFunc(c.Drops, (*Drop).Wanted)
}

func (c *Campaign) Prioritized() bool {
	return slices.Contains(c.settings.Priority, c.Game.Name) || c.IsPinned() || c.IsChannelBadge
}

func (c *Campaign) IsPinned() bool { return c.settings.PinnedCampaign == c.ID }

func (c *Campaign) IsIgnored() bool { return settings.Contains(c.settings.IgnoredCampaigns, c.ID) }

func (c *Campaign) CanPin() bool {
	if !c.Active() || c.IsIgnored() {
		return false
	}
	now := time.Now()
	return slices.ContainsFunc(c.Drops, func(d *Drop) bool {
		return !d.IsClaimed && !d.IsIgnored() && d.RequiredMinutes > 0 && d.EndsAt.After(now) &&
			(!c.IsReward || d.RewardActive()) &&
			slices.ContainsFunc(d.Benefits, func(b Benefit) bool { return b.IsBadgeOrEmote() || c.Linked })
	})
}

func (c *Campaign) Finished() bool {
	for _, d := range c.Drops {
		if !d.IsClaimed && d.RequiredMinutes > 0 {
			return false
		}
	}
	return true
}

func (c *Campaign) ClaimedDrops() int {
	n := 0
	for _, d := range c.Drops {
		if d.IsClaimed {
			n++
		}
	}
	return n
}

func (c *Campaign) RequiredMinutes() int {
	if len(c.Drops) == 0 {
		return 0
	}
	m := math.MinInt
	for _, d := range c.Drops {
		m = max(m, d.TotalRequiredMinutes())
	}
	return m
}

func (c *Campaign) RemainingMinutes() int {
	if len(c.Drops) == 0 {
		return 0
	}
	m := math.MinInt
	for _, d := range c.Drops {
		m = max(m, d.TotalRemainingMinutes())
	}
	return m
}

func (c *Campaign) Progress() float64 {
	if len(c.Drops) == 0 {
		return 0
	}
	sum := 0.0
	for _, d := range c.Drops {
		sum += d.Progress()
	}
	return sum / float64(len(c.Drops))
}

func (c *Campaign) Availability() float64 {
	m := math.Inf(1)
	for _, d := range c.Drops {
		m = math.Min(m, d.Availability())
	}
	return m
}

// FirstDrop is the drop that can be earned now and finishes first.
func (c *Campaign) FirstDrop() *Drop {
	var best *Drop
	for _, d := range c.Drops {
		if d.CanEarn(nil, false) && (best == nil || d.RemainingMinutes() < best.RemainingMinutes()) {
			best = d
		}
	}
	return best
}

func (c *Campaign) Drop(id string) *Drop { return c.dropsByID[id] }

func (c *Campaign) preconditionsChain() map[string]bool {
	out := map[string]bool{}
	for _, d := range c.Drops {
		if !d.IsClaimed {
			for _, id := range d.PreconditionDrops {
				out[id] = true
			}
		}
	}
	return out
}

// Allows reports whether the campaign can be earned on the channel by its channel list.
func (c *Campaign) Allows(ch *Channel) bool {
	return len(c.AllowedChannels) == 0 || slices.ContainsFunc(c.AllowedChannels, ch.Is)
}

func (c *Campaign) baseCanEarn(ch *Channel, ignoreChannelStatus bool) bool {
	if !c.Eligible() || !c.Active() {
		return false
	}
	if ch == nil {
		return true
	}
	if !c.Allows(ch) {
		return false
	}
	g := ch.Game()
	return ignoreChannelStatus || (g != nil && g.ID == c.Game.ID) || c.Game.IsSpecial() || c.IsChannelBadge
}

// CanEarn reports whether a drop of the campaign can be earned now, on the channel if given.
func (c *Campaign) CanEarn(ch *Channel, ignoreChannelStatus bool) bool {
	return c.baseCanEarn(ch, ignoreChannelStatus) && slices.ContainsFunc(c.Drops, (*Drop).baseCanEarn)
}

func (c *Campaign) CanFinish() bool {
	now := time.Now()
	return c.Eligible() && c.valid && !c.StartsAt.After(now) && c.EndsAt.After(now) &&
		slices.ContainsFunc(c.Drops, (*Drop).canFinish)
}

// WaitsForRepeat reports whether a reward is done for now and can be continued before it ends.
func (c *Campaign) WaitsForRepeat() bool {
	return c.Eligible() && c.Active() && slices.ContainsFunc(c.Drops, func(d *Drop) bool {
		return d.RewardStatus == RewardWaiting && !d.RewardActive() && !d.IsClaimed && !d.IsIgnored() &&
			d.NextRepeatAt.Before(d.EndsAt)
	})
}

func (c *Campaign) CanEarnWithin(stamp time.Time) bool {
	return c.Eligible() && c.valid && c.EndsAt.After(time.Now()) && c.StartsAt.Before(stamp) &&
		slices.ContainsFunc(c.Drops, func(d *Drop) bool { return d.canEarnWithin(stamp) })
}

// BumpMinutes counts a watched minute on the drops that can be earned on the channel.
// It returns true if one of them reached the extra minutes limit.
func (c *Campaign) BumpMinutes(ch *Channel) bool {
	reached := false
	for _, d := range c.Drops {
		if d.bumpMinutes(ch) {
			reached = true
		}
	}
	return reached
}

func (c *Campaign) String() string {
	return c.Game.Name + ", " + c.Name + ", " + strconv.Itoa(c.ClaimedDrops()) + "/" + strconv.Itoa(c.TotalDrops())
}
