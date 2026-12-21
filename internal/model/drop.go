package model

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

// MaxExtraMinutes is how many minutes a drop may be counted ahead of what Twitch reports.
const MaxExtraMinutes = 15

type BenefitType int

const (
	BenefitUnknown BenefitType = iota
	BenefitBadge
	BenefitEmote
	BenefitDirectEntitlement
)

type Benefit struct {
	ID       string
	Name     string
	ImageURL string
	Type     BenefitType
}

func newBenefit(data *BenefitData) Benefit {
	if data == nil {
		return Benefit{}
	}
	b := Benefit{ID: data.ID, Name: data.Name, ImageURL: data.ImageAssetURL}
	switch data.DistributionType {
	case "BADGE":
		b.Type = BenefitBadge
	case "EMOTE":
		b.Type = BenefitEmote
	case "DIRECT_ENTITLEMENT":
		b.Type = BenefitDirectEntitlement
	}
	return b
}

func (b Benefit) IsBadgeOrEmote() bool { return b.Type == BenefitBadge || b.Type == BenefitEmote }

type RewardStatus int

const (
	RewardUnknown RewardStatus = iota
	RewardLocked
	RewardInProgress
	RewardEarned
	// RewardWaiting has today's minutes of a repeated reward done; the next repeat opens at NextRepeatAt.
	RewardWaiting
	RewardClaimable
	RewardClaimed
)

// Drop is a time-based drop of a campaign.
type Drop struct {
	Campaign            *Campaign
	ID                  string
	Name                string
	Benefits            []Benefit
	StartsAt            time.Time
	EndsAt              time.Time
	PreconditionDrops   []string
	RequiredMinutes     int
	ClaimID             string
	IsClaimed           bool
	RealCurrentMinutes  int
	ExtraCurrentMinutes int
	RewardStatus        RewardStatus
	// Repeats is how many times the minutes have to be watched, once per day, if more than once.
	Repeats      int
	RepeatsDone  int
	NextRepeatAt time.Time
}

func newDrop(c *Campaign, data DropData, claimed map[string]time.Time) (*Drop, error) {
	d := &Drop{
		Campaign:        c,
		ID:              data.ID,
		Name:            data.Name,
		RequiredMinutes: int(data.RequiredMinutesWatched),
	}
	for _, edge := range data.BenefitEdges {
		d.Benefits = append(d.Benefits, newBenefit(edge.Benefit))
	}
	var err error
	if d.StartsAt, err = parseTime(data.StartAt); err != nil {
		return nil, err
	}
	if d.EndsAt, err = parseTime(data.EndAt); err != nil {
		return nil, err
	}
	for _, p := range data.PreconditionDrops {
		d.PreconditionDrops = append(d.PreconditionDrops, p.ID)
	}
	if self := data.Self; self != nil {
		if self.DropInstanceID != nil {
			d.ClaimID = *self.DropInstanceID
		}
		d.IsClaimed = self.IsClaimed
		d.RealCurrentMinutes = int(self.CurrentMinutesWatched)
	} else {
		awarded := 0
		inRange := true
		for _, b := range d.Benefits {
			at, ok := claimed[b.ID]
			if !ok {
				continue
			}
			awarded++
			if at.Before(d.StartsAt) || !at.Before(d.EndsAt) {
				inRange = false
			}
		}
		d.IsClaimed = awarded > 0 && inRange
	}
	if d.IsClaimed {
		d.RealCurrentMinutes = d.RequiredMinutes
	}
	if c.IsChannelBadge {
		d.RewardStatus = RewardInProgress
	}
	return d, nil
}

func (d *Drop) settings() *settings.Settings { return d.Campaign.settings }

func (d *Drop) CurrentMinutes() int { return d.RealCurrentMinutes + d.ExtraCurrentMinutes }

func (d *Drop) RemainingMinutes() int { return d.RequiredMinutes - d.CurrentMinutes() }

func (d *Drop) preconditionMax(f func(*Drop) int) int {
	m := 0
	for i, id := range d.PreconditionDrops {
		v := 0
		if p := d.Campaign.Drop(id); p != nil {
			v = f(p)
		}
		if i == 0 || v > m {
			m = v
		}
	}
	return m
}

func (d *Drop) TotalRequiredMinutes() int {
	return d.RequiredMinutes + d.preconditionMax((*Drop).TotalRequiredMinutes)
}

func (d *Drop) TotalRemainingMinutes() int {
	return d.RemainingMinutes() + d.preconditionMax((*Drop).TotalRemainingMinutes)
}

func (d *Drop) Progress() float64 {
	switch current := d.CurrentMinutes(); {
	case current <= 0 || d.RequiredMinutes <= 0:
		return 0
	case current >= d.RequiredMinutes:
		return 1
	default:
		return float64(current) / float64(d.RequiredMinutes)
	}
}

func (d *Drop) Availability() float64 {
	now := time.Now()
	if remaining := d.TotalRemainingMinutes(); d.RequiredMinutes > 0 && remaining > 0 && now.Before(d.EndsAt) {
		return d.EndsAt.Sub(now).Minutes() / float64(remaining)
	}
	return math.Inf(1)
}

func (d *Drop) PreconditionsMet() bool {
	for _, id := range d.PreconditionDrops {
		if p := d.Campaign.Drop(id); p != nil && !p.IsClaimed {
			return false
		}
	}
	return true
}

func (d *Drop) CanClaim() bool {
	c := d.Campaign
	allBadges := len(d.Benefits) > 0 && !slices.ContainsFunc(d.Benefits, func(b Benefit) bool { return !b.IsBadgeOrEmote() })
	return d.ClaimID != "" && !d.IsClaimed && !c.IsReward && (c.Linked || allBadges) &&
		time.Now().Before(c.EndsAt.Add(24*time.Hour))
}

func (d *Drop) Wanted() bool { return slices.ContainsFunc(d.Benefits, d.isWanted) }

func (d *Drop) IsIgnored() bool {
	return d.Campaign.IsIgnored() || settings.Contains(d.settings().IgnoredDrops, d.ID)
}

func (d *Drop) isWanted(b Benefit) bool {
	s := d.settings()
	prioritized := d.Campaign.Prioritized()
	switch b.Type {
	case BenefitBadge:
		return prioritized || s.MineBadges
	case BenefitEmote:
		return prioritized || s.MineEmotes
	default:
		return d.Campaign.Linked && (prioritized || s.MineGameItems)
	}
}

func (d *Drop) RewardsText() string {
	names := make([]string, len(d.Benefits))
	for i, b := range d.Benefits {
		names[i] = b.Name
	}
	return strings.Join(names, ", ")
}

func (d *Drop) baseEarnConditions() bool {
	c := d.Campaign
	if c.IsReward && !d.RewardActive() {
		return false
	}
	if !d.PreconditionsMet() || d.IsClaimed || d.IsIgnored() {
		return false
	}
	if len(d.Benefits) > 0 {
		if !d.Wanted() {
			return false
		}
	} else if !c.preconditionsChain()[d.ID] {
		return false
	}
	return d.RequiredMinutes > 0 && d.ExtraCurrentMinutes < MaxExtraMinutes
}

func (d *Drop) baseCanEarn() bool {
	now := time.Now()
	return d.baseEarnConditions() && !d.StartsAt.After(now) && now.Before(d.EndsAt)
}

// canFinish is true once the drop started and the watch time left, including drops it depends on, fits before it ends.
func (d *Drop) canFinish() bool {
	now := time.Now()
	return d.baseEarnConditions() && !d.StartsAt.After(now) &&
		!now.Add(time.Duration(d.TotalRemainingMinutes())*time.Minute).After(d.EndsAt)
}

func (d *Drop) canEarnWithin(stamp time.Time) bool {
	return d.baseEarnConditions() && d.EndsAt.After(time.Now()) && d.StartsAt.Before(stamp)
}

// CanEarn reports whether the drop can be earned now, on the channel if given.
func (d *Drop) CanEarn(ch *Channel, ignoreChannelStatus bool) bool {
	return d.baseCanEarn() && d.Campaign.baseCanEarn(ch, ignoreChannelStatus)
}

// ApplyRewardProgress applies the progress Twitch reports for a reward campaign; nil means none. repeats is how
// many times, once per day, the minutes have to be watched.
func (d *Drop) ApplyRewardProgress(p *RewardProgress, repeats int) {
	d.Repeats, d.RepeatsDone, d.NextRepeatAt = 0, 0, time.Time{}
	switch {
	case p != nil:
		minutes := int(p.CurrentMinutesWatched)
		var nextEligible time.Time
		if p.NextEligibleAt != nil {
			nextEligible, _ = parseTime(*p.NextEligibleAt)
		}
		status := ""
		if p.Status != nil {
			status = *p.Status
		}
		switch {
		case status == "CLAIMED" || status == "FULFILLED":
			d.RewardStatus = RewardClaimed
		case status == "CLAIMABLE":
			d.RewardStatus = RewardClaimable
		case status == "IN_PROGRESS" && repeats > 1:
			d.Repeats, d.RepeatsDone = repeats, int(p.GrantCount)
			minutes = d.applyRepeat(p, minutes, nextEligible)
		case status == "IN_PROGRESS" && (minutes >= d.RequiredMinutes || nextEligible.After(time.Now())):
			d.RewardStatus = RewardEarned
		case status == "IN_PROGRESS":
			d.RewardStatus = RewardInProgress
		default:
			d.RewardStatus = RewardLocked
		}
		d.RealCurrentMinutes = min(max(minutes, 0), d.RequiredMinutes)
	case d.Campaign.IsChannelBadge:
		// Twitch only reports progress once the viewer has started watching for a channel badge.
		d.RewardStatus = RewardInProgress
	default:
		d.RewardStatus = RewardLocked
	}
	d.IsClaimed = d.RewardStatus == RewardClaimed
	d.ExtraCurrentMinutes = 0
}

// applyRepeat sets the status of a repeated reward in progress and returns the minutes of the current repeat.
func (d *Drop) applyRepeat(p *RewardProgress, minutes int, nextEligible time.Time) int {
	now := time.Now()
	var windowEnd time.Time
	if p.CurrentWindow != nil {
		windowEnd, _ = parseTime(p.CurrentWindow.ExpiresAt)
	}
	switch {
	case nextEligible.After(now):
		d.RewardStatus, d.NextRepeatAt = RewardWaiting, nextEligible
	case !windowEnd.IsZero() && !windowEnd.After(now):
		// Twitch keeps the minutes of the last window until the next one starts.
		d.RewardStatus = RewardInProgress
		return 0
	case minutes >= d.RequiredMinutes:
		d.RewardStatus, d.NextRepeatAt = RewardWaiting, windowEnd
	default:
		d.RewardStatus = RewardInProgress
	}
	return minutes
}

// RewardActive reports whether the reward can be progressed now.
func (d *Drop) RewardActive() bool {
	return d.RewardStatus == RewardInProgress ||
		d.RewardStatus == RewardWaiting && !d.NextRepeatAt.IsZero() && !time.Now().Before(d.NextRepeatAt)
}

func (d *Drop) updateRealMinutes(delta int) {
	if d.RealCurrentMinutes+delta < 0 {
		d.RealCurrentMinutes = 0
	}
	if d.RealCurrentMinutes+delta < d.RequiredMinutes {
		d.RealCurrentMinutes += delta
	} else {
		d.RealCurrentMinutes = d.RequiredMinutes
	}
	d.ExtraCurrentMinutes = 0
}

func (d *Drop) bumpMinutes(ch *Channel) bool {
	if !d.CanEarn(ch, false) {
		return false
	}
	d.ExtraCurrentMinutes++
	return d.ExtraCurrentMinutes >= MaxExtraMinutes
}

// UpdateMinutes sets the minutes Twitch reports, moving the other drops of the campaign by as much.
func (d *Drop) UpdateMinutes(minutes int) {
	delta := minutes - d.RealCurrentMinutes
	if d.RealCurrentMinutes+delta < 0 {
		delta = -d.RealCurrentMinutes
	} else if d.RealCurrentMinutes+delta > d.RequiredMinutes {
		delta = d.RequiredMinutes - d.RealCurrentMinutes
	}
	d.Campaign.UpdateRealMinutes(delta)
}

// MarkClaimed records a successful claim.
func (d *Drop) MarkClaimed() {
	d.IsClaimed = true
	d.RealCurrentMinutes = d.RequiredMinutes
	d.ExtraCurrentMinutes = 0
}

func (d *Drop) String() string { return d.Name + " (" + d.RewardsText() + ")" }

// RewardProgress is the progress of a reward group from DropChannelCampaignsProgress.
type RewardProgress struct {
	Status                *string         `json:"status"`
	NextEligibleAt        *string         `json:"nextEligibleAt"`
	CurrentMinutesWatched twitch.Int      `json:"currentMinutesWatched"`
	GrantCount            twitch.Int      `json:"grantCount"`
	CurrentWindow         *ProgressWindow `json:"currentWindow"`
}

// ProgressWindow starts with the first minute Twitch counts and lasts one repeat.
type ProgressWindow struct {
	StartedAt string `json:"startedAt"`
	ExpiresAt string `json:"expiresAt"`
}
