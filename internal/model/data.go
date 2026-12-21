// Package model holds campaigns, drops and channels, and parses them from Twitch's responses.
package model

import (
	"strings"

	"github.com/rakijah/autolurk/internal/twitch"
)

// CampaignData is a campaign as Twitch describes it, merged from several responses.
type CampaignData struct {
	ID             string        `json:"id"`
	Name           string        `json:"name,omitzero"`
	Status         string        `json:"status,omitzero"`
	StartAt        string        `json:"startAt,omitzero"`
	EndAt          string        `json:"endAt,omitzero"`
	AccountLinkURL string        `json:"accountLinkURL,omitzero"`
	IsReward       bool          `json:"isReward,omitzero"`
	IsChannelBadge bool          `json:"isChannelBadge,omitzero"`
	Game           *GameData     `json:"game,omitzero"`
	Self           *CampaignSelf `json:"self,omitzero"`
	Allow          *AllowData    `json:"allow,omitzero"`
	TimeBasedDrops []DropData    `json:"timeBasedDrops,omitzero"`
}

type GameData struct {
	ID          twitch.Int `json:"id"`
	Name        string     `json:"name,omitzero"`
	DisplayName string     `json:"displayName,omitzero"`
	Slug        string     `json:"slug,omitzero"`
	BoxArtURL   string     `json:"boxArtURL,omitzero"`
}

type CampaignSelf struct {
	IsAccountConnected *bool `json:"isAccountConnected,omitzero"`
}

type AllowData struct {
	IsEnabled *bool      `json:"isEnabled,omitzero"`
	Channels  []UserData `json:"channels,omitzero"`
}

// UserData is a Twitch user. Campaign channel lists name the login "name".
type UserData struct {
	ID              twitch.Int `json:"id"`
	Login           string     `json:"login,omitzero"`
	Name            string     `json:"name,omitzero"`
	DisplayName     string     `json:"displayName,omitzero"`
	ProfileImageURL string     `json:"profileImageURL,omitzero"`
}

type DropData struct {
	ID                     string        `json:"id"`
	Name                   string        `json:"name,omitzero"`
	StartAt                string        `json:"startAt,omitzero"`
	EndAt                  string        `json:"endAt,omitzero"`
	RequiredMinutesWatched twitch.Int    `json:"requiredMinutesWatched"`
	PreconditionDrops      []IDData      `json:"preconditionDrops,omitzero"`
	BenefitEdges           []BenefitEdge `json:"benefitEdges,omitzero"`
	Self                   *DropSelf     `json:"self,omitzero"`
}

type IDData struct {
	ID string `json:"id"`
}

type BenefitEdge struct {
	Benefit *BenefitData `json:"benefit,omitzero"`
}

type BenefitData struct {
	ID               string `json:"id"`
	Name             string `json:"name,omitzero"`
	ImageAssetURL    string `json:"imageAssetURL,omitzero"`
	DistributionType string `json:"distributionType,omitzero"`
}

type DropSelf struct {
	DropInstanceID        *string    `json:"dropInstanceID,omitzero"`
	IsClaimed             bool       `json:"isClaimed,omitzero"`
	CurrentMinutesWatched twitch.Int `json:"currentMinutesWatched,omitzero"`
}

func pick(primary, secondary string) string {
	if primary != "" {
		return primary
	}
	return secondary
}

func pickPtr[T any](primary, secondary *T) *T {
	if primary != nil {
		return primary
	}
	return secondary
}

// Merge combines two descriptions of a campaign. Primary values win; lists are taken whole.
func Merge(primary, secondary CampaignData) CampaignData {
	out := CampaignData{
		ID:             pick(primary.ID, secondary.ID),
		Name:           pick(primary.Name, secondary.Name),
		Status:         pick(primary.Status, secondary.Status),
		StartAt:        pick(primary.StartAt, secondary.StartAt),
		EndAt:          pick(primary.EndAt, secondary.EndAt),
		AccountLinkURL: pick(primary.AccountLinkURL, secondary.AccountLinkURL),
		IsReward:       primary.IsReward || secondary.IsReward,
		IsChannelBadge: primary.IsChannelBadge || secondary.IsChannelBadge,
		Game:           pickPtr(primary.Game, secondary.Game),
		Self:           pickPtr(primary.Self, secondary.Self),
		Allow:          pickPtr(primary.Allow, secondary.Allow),
		TimeBasedDrops: primary.TimeBasedDrops,
	}
	if out.TimeBasedDrops == nil {
		out.TimeBasedDrops = secondary.TimeBasedDrops
	}
	if primary.Game != nil && secondary.Game != nil {
		g := *primary.Game
		if g.ID == 0 {
			g.ID = secondary.Game.ID
		}
		g.Name = pick(g.Name, secondary.Game.Name)
		g.DisplayName = pick(g.DisplayName, secondary.Game.DisplayName)
		g.Slug = pick(g.Slug, secondary.Game.Slug)
		g.BoxArtURL = pick(g.BoxArtURL, secondary.Game.BoxArtURL)
		out.Game = &g
	}
	if primary.Self != nil && secondary.Self != nil {
		out.Self = &CampaignSelf{IsAccountConnected: pickPtr(primary.Self.IsAccountConnected, secondary.Self.IsAccountConnected)}
	}
	if primary.Allow != nil && secondary.Allow != nil {
		a := AllowData{IsEnabled: pickPtr(primary.Allow.IsEnabled, secondary.Allow.IsEnabled), Channels: primary.Allow.Channels}
		if a.Channels == nil {
			a.Channels = secondary.Allow.Channels
		}
		out.Allow = &a
	}
	return out
}

// Shared returns the campaign without the parts that depend on the account.
func (d CampaignData) Shared() CampaignData {
	d.Self = nil
	drops := make([]DropData, len(d.TimeBasedDrops))
	for i, drop := range d.TimeBasedDrops {
		drop.Self = nil
		drops[i] = drop
	}
	d.TimeBasedDrops = drops
	return d
}

// Fingerprint changes when a listed campaign changes in a way that needs fresh details.
func (d CampaignData) Fingerprint() string {
	return strings.Join([]string{d.Status, d.StartAt, d.EndAt, d.Name}, "|")
}

// StreamUser is a channel with its stream, as VideoPlayerStreamInfoOverlayChannel returns it.
type StreamUser struct {
	ID                twitch.Int         `json:"id"`
	Login             string             `json:"login"`
	DisplayName       string             `json:"displayName"`
	ProfileImageURL   string             `json:"profileImageURL"`
	Stream            *StreamData        `json:"stream"`
	BroadcastSettings *BroadcastSettings `json:"broadcastSettings"`
}

type StreamData struct {
	ID           twitch.Int `json:"id"`
	ViewersCount twitch.Int `json:"viewersCount"`
}

type BroadcastSettings struct {
	Title string    `json:"title"`
	Game  *GameData `json:"game"`
}

// DirectoryStream is a stream listed in a game directory.
type DirectoryStream struct {
	ID           twitch.Int `json:"id"`
	Title        string     `json:"title"`
	ViewersCount twitch.Int `json:"viewersCount"`
	Game         *GameData  `json:"game"`
	Broadcaster  *UserData  `json:"broadcaster"`
}
