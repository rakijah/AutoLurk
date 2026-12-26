package model

import (
	"encoding/json/jsontext"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/twitch"
)

// OwnedCampaign is a campaign from channelOwnedDropCampaigns.
type OwnedCampaign struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	BrandName    string        `json:"brandName"`
	Status       string        `json:"status"`
	StartAt      string        `json:"startAt"`
	EndAt        string        `json:"endAt"`
	ImageURL     string        `json:"imageURL"`
	RewardGroups []OwnedReward `json:"rewardGroups"`
}

type OwnedReward struct {
	ID               string `json:"id"`
	ProgressCriteria *struct {
		RequirementType string `json:"requirementType"`
		Requirements    *struct {
			MinutesWatched twitch.Int `json:"minutesWatched"`
		} `json:"requirements"`
	} `json:"progressCriteria"`
	Rewards []struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		DistributionType string `json:"distributionType"`
		ThumbnailURL     string `json:"thumbnailURL"`
	} `json:"rewards"`
}

// SubBadgeEnd returns when a streamer's active badge for subscribers ends. It returns false for other campaigns.
func SubBadgeEnd(c OwnedCampaign) (time.Time, bool) {
	if c.BrandName != "CREATOR_LED_BADGE_CAMPAIGN" || c.Status != "ACTIVE" {
		return time.Time{}, false
	}
	for _, group := range c.RewardGroups {
		if group.ProgressCriteria != nil && group.ProgressCriteria.RequirementType == "SUB" {
			end, err := time.Parse(time.RFC3339, c.EndAt)
			return end, err == nil
		}
	}
	return time.Time{}, false
}

// ChannelBadgeCampaign turns a streamer's badge campaign into a campaign earned on their channel.
// It returns false for other campaigns.
func ChannelBadgeCampaign(c OwnedCampaign, channel UserData) (CampaignData, bool) {
	if c.BrandName != "CREATOR_LED_BADGE_CAMPAIGN" || (c.Status != "ACTIVE" && c.Status != "UPCOMING") {
		return CampaignData{}, false
	}
	var drops []DropData
	for _, group := range c.RewardGroups {
		criteria := group.ProgressCriteria
		minutes := 0
		if criteria != nil && criteria.Requirements != nil {
			minutes = int(criteria.Requirements.MinutesWatched)
		}
		if criteria == nil || criteria.RequirementType != "WATCH" || minutes <= 0 {
			continue
		}
		names := make([]string, len(group.Rewards))
		edges := make([]BenefitEdge, len(group.Rewards))
		for i, r := range group.Rewards {
			names[i] = r.Name
			edges[i] = BenefitEdge{Benefit: &BenefitData{
				ID: r.ID, Name: r.Name, ImageAssetURL: r.ThumbnailURL, DistributionType: r.DistributionType,
			}}
		}
		drops = append(drops, DropData{
			ID:                     group.ID,
			Name:                   strings.Join(names, ", "),
			StartAt:                c.StartAt,
			EndAt:                  c.EndAt,
			RequiredMinutesWatched: twitch.Int(minutes),
			BenefitEdges:           edges,
		})
	}
	if len(drops) == 0 {
		return CampaignData{}, false
	}
	name := pick(channel.DisplayName, channel.Login)
	connected := true
	return CampaignData{
		ID:             c.ID,
		Name:           c.Name,
		IsReward:       true,
		IsChannelBadge: true,
		Status:         c.Status,
		StartAt:        c.StartAt,
		EndAt:          c.EndAt,
		AccountLinkURL: "https://www.twitch.tv/" + channel.Login,
		Self:           &CampaignSelf{IsAccountConnected: &connected},
		// Negative, so it can't collide with a real game ID.
		Game: &GameData{
			ID:        -channel.ID,
			Name:      name + " channel badge",
			BoxArtURL: c.ImageURL,
		},
		Allow:          &AllowData{Channels: []UserData{{ID: channel.ID, Name: channel.Login, DisplayName: name}}},
		TimeBasedDrops: drops,
	}, true
}

// RewardCampaign is a campaign from rewardCampaignsAvailableToUser.
type RewardCampaign struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	IsSitewide bool           `json:"isSitewide"`
	Game       jsontext.Value `json:"game"`
	StartsAt   string         `json:"startsAt"`
	EndsAt     string         `json:"endsAt"`
	AboutURL   string         `json:"aboutURL"`
	Image      *struct {
		Image1xURL string `json:"image1xURL"`
	} `json:"image"`
	RewardGroups []struct {
		ID                 string `json:"id"`
		UnlockRequirements *struct {
			MinuteWatchedGoal twitch.Int `json:"minuteWatchedGoal"`
			SubsGoal          twitch.Int `json:"subsGoal"`
			TurboSubsGoal     twitch.Int `json:"turboSubsGoal"`
			EventTriggerGoal  twitch.Int `json:"eventTriggerGoal"`
		} `json:"unlockRequirements"`
		Rewards []struct {
			ID             string  `json:"id"`
			Name           string  `json:"name"`
			EarnableUntil  *string `json:"earnableUntil"`
			ThumbnailImage *struct {
				Image1xURL string `json:"image1xURL"`
			} `json:"thumbnailImage"`
		} `json:"rewards"`
	} `json:"rewardGroups"`
}

// SitewideRewardCampaign turns a sitewide reward campaign into a Just Chatting campaign.
// It returns false for other reward campaigns.
func SitewideRewardCampaign(r RewardCampaign) (CampaignData, bool) {
	if !r.IsSitewide || (len(r.Game) > 0 && r.Game[0] == '{') {
		return CampaignData{}, false
	}
	var drops []DropData
	for _, group := range r.RewardGroups {
		req := group.UnlockRequirements
		if req == nil || req.MinuteWatchedGoal <= 0 || req.SubsGoal > 0 || req.TurboSubsGoal > 0 || req.EventTriggerGoal > 0 {
			continue
		}
		names := make([]string, len(group.Rewards))
		edges := make([]BenefitEdge, len(group.Rewards))
		endAt := r.EndsAt
		found := false
		for i, reward := range group.Rewards {
			names[i] = reward.Name
			image := ""
			if reward.ThumbnailImage != nil {
				image = reward.ThumbnailImage.Image1xURL
			}
			edges[i] = BenefitEdge{Benefit: &BenefitData{
				ID: reward.ID, Name: reward.Name, ImageAssetURL: image, DistributionType: "BADGE",
			}}
			if !found && reward.EarnableUntil != nil {
				endAt, found = *reward.EarnableUntil, true
			}
		}
		drops = append(drops, DropData{
			ID:                     group.ID,
			Name:                   strings.Join(names, ", "),
			StartAt:                r.StartsAt,
			EndAt:                  endAt,
			RequiredMinutesWatched: req.MinuteWatchedGoal,
			BenefitEdges:           edges,
		})
	}
	if len(drops) == 0 {
		return CampaignData{}, false
	}
	image := ""
	if r.Image != nil {
		image = r.Image.Image1xURL
	}
	connected := true
	return CampaignData{
		ID:             r.ID,
		Name:           r.Name,
		IsReward:       true,
		Status:         "ACTIVE",
		StartAt:        r.StartsAt,
		EndAt:          r.EndsAt,
		AccountLinkURL: r.AboutURL,
		Self:           &CampaignSelf{IsAccountConnected: &connected},
		Game: &GameData{
			ID:        twitch.Int(JustChattingID),
			Name:      "Just Chatting",
			Slug:      "just-chatting",
			BoxArtURL: image,
		},
		TimeBasedDrops: drops,
	}, true
}
