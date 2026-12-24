package miner

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

const maxRecommendedCategories = 10

// idleBadge is a channel badge to earn while there is nothing else to watch.
type idleBadge struct {
	user     model.UserData
	campaign *model.Campaign
}

// idleSource looks up what the search for an idle badge needs.
type idleSource interface {
	recommendedCategories(ctx context.Context) ([]string, error)
	// streams returns the live channels of the category that match the settings, best first.
	streams(ctx context.Context, category string) ([]model.UserData, error)
	badges(ctx context.Context, channelIDs []string) (ownedCampaignsResponse, error)
	progress(ctx context.Context, channelID int64) (channelProgressResponse, error)
}

type twitchIdle struct{ m *Miner }

var _ idleSource = twitchIdle{}

func (t twitchIdle) recommendedCategories(ctx context.Context) ([]string, error) {
	data, err := t.m.gql1(ctx, twitch.SideNav)
	if err != nil {
		return nil, err
	}
	nav, _ := twitch.Decode[sideNavData](data)
	names := nav.categories()
	return names[:min(len(names), maxRecommendedCategories)], nil
}

type recommendedStreamsData struct {
	Game *struct {
		Streams *struct {
			Edges []struct {
				Node *struct {
					Broadcaster *model.UserData `json:"broadcaster"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"streams"`
	} `json:"game"`
}

func (t twitchIdle) streams(ctx context.Context, category string) ([]model.UserData, error) {
	var ops []twitch.Op
	for _, vars := range idleStreamVars(t.m.Settings.IdleBadges, category) {
		ops = append(ops, twitch.RecommendedStreams.With(vars))
	}
	responses, err := t.m.gql(ctx, ops...)
	if err != nil {
		return nil, err
	}
	lists := make([][]model.UserData, len(responses))
	for i, r := range responses {
		data, _ := twitch.Decode[recommendedStreamsData](r)
		if data.Game == nil || data.Game.Streams == nil {
			continue
		}
		for _, e := range data.Game.Streams.Edges {
			if e.Node != nil && e.Node.Broadcaster != nil {
				lists[i] = append(lists[i], *e.Node.Broadcaster)
			}
		}
	}
	return interleave(lists), nil
}

func (t twitchIdle) badges(ctx context.Context, channelIDs []string) (ownedCampaignsResponse, error) {
	return t.m.fetchOwnedCampaigns(ctx, channelIDs)
}

func (t twitchIdle) progress(ctx context.Context, channelID int64) (channelProgressResponse, error) {
	return t.m.channelProgress(ctx, channelID)
}

// idleStreamVars returns the variables of each request for the streams of a category. Twitch only returns streams
// with all tags of a request, so matching any of them takes one request per tag.
func idleStreamVars(s settings.IdleBadges, category string) []twitch.Vars {
	request := func(tags []string) twitch.Vars {
		options := twitch.Vars{}
		if len(s.Languages) > 0 {
			options["broadcasterLanguages"] = s.Languages
		}
		if len(tags) > 0 {
			options["freeformTags"] = tags
		}
		return twitch.Vars{"category": category, "options": options}
	}
	if s.MatchAllTags || len(s.Tags) == 0 {
		return []twitch.Vars{request(s.Tags)}
	}
	out := make([]twitch.Vars, len(s.Tags))
	for i, tag := range s.Tags {
		out[i] = request([]string{tag})
	}
	return out
}

// interleave returns the first user of each list, then the second of each and so on, without duplicates.
func interleave(lists [][]model.UserData) []model.UserData {
	var out []model.UserData
	seen := map[twitch.Int]bool{}
	for i, more := 0, true; more; i++ {
		more = false
		for _, list := range lists {
			if i >= len(list) {
				continue
			}
			more = true
			if u := list[i]; !seen[u.ID] {
				seen[u.ID] = true
				out = append(out, u)
			}
		}
	}
	return out
}

// findIdleBadge returns a badge that was already started, or else the first one that can be earned in the order of
// the categories. It returns nil if there is none.
func (m *Miner) findIdleBadge(ctx context.Context, src idleSource) (*idleBadge, error) {
	var started []model.UserData
	for _, b := range m.Settings.StartedBadges {
		c := b.Channel
		started = append(started, model.UserData{ID: twitch.Int(c.ID), Login: c.Login, DisplayName: c.Name, ProfileImageURL: c.AvatarURL})
	}
	if badge, err := m.pickIdleBadge(ctx, src, started); badge != nil || err != nil {
		return badge, err
	}
	categories, err := m.idleCategories(ctx, src)
	if err != nil {
		return nil, err
	}
	checked := map[twitch.Int]bool{}
	for _, category := range categories {
		found, err := src.streams(ctx, category)
		if err != nil {
			if !isGQLError(err) {
				return nil, err
			}
			m.logf("Streams for idle badges unavailable in %s: %v", category, err)
			continue
		}
		var users []model.UserData
		for _, u := range found {
			if !checked[u.ID] {
				checked[u.ID] = true
				users = append(users, u)
			}
		}
		if badge, err := m.pickIdleBadge(ctx, src, users); badge != nil || err != nil {
			return badge, err
		}
	}
	return nil, nil
}

// idleCategories returns the categories to search, without the ones on the blacklist.
func (m *Miner) idleCategories(ctx context.Context, src idleSource) ([]string, error) {
	names := slices.Clone(m.Settings.IdleBadges.Categories)
	if m.Settings.IdleBadges.RecommendedCategories {
		recommended, err := src.recommendedCategories(ctx)
		if err != nil {
			if !isGQLError(err) {
				return nil, err
			}
			m.logf("Recommended categories unavailable: %v", err)
		}
		names = append(names, recommended...)
	}
	var out []string
	for _, name := range names {
		same := func(other string) bool { return strings.EqualFold(name, other) }
		if !slices.ContainsFunc(out, same) && !slices.ContainsFunc(m.Settings.Exclude, same) {
			out = append(out, name)
		}
	}
	return out, nil
}

// pickIdleBadge returns the badge of the first user that has one that can still be earned.
func (m *Miner) pickIdleBadge(ctx context.Context, src idleSource, users []model.UserData) (*idleBadge, error) {
	var ids []string
	for _, u := range users {
		if !m.stalled[int64(u.ID)].After(time.Now()) {
			ids = append(ids, idString(int64(u.ID)))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	owned, err := src.badges(ctx, ids)
	if err != nil {
		return nil, err
	}
	campaigns := map[twitch.Int][]model.OwnedCampaign{}
	for _, o := range owned.Owned {
		if o.Channel != nil {
			campaigns[o.Channel.ID] = o.Campaigns
		}
	}
	for _, user := range users {
		// The badges of listed channels and the ones removed from the list have been seen.
		for _, data := range m.newBadges(user, campaigns[user.ID]) {
			if m.earnedBadges[data.ID] {
				continue
			}
			c, err := model.NewCampaign(m.Settings, data, nil)
			if err != nil {
				m.logf("Skipping malformed campaign %s: %v", data.ID, err)
				continue
			}
			if !c.CanEarn(nil, false) {
				continue
			}
			progress, err := src.progress(ctx, int64(user.ID))
			if err != nil {
				if !isGQLError(err) {
					return nil, err
				}
				m.logf("Badge progress unavailable for %s: %v", user.Login, err)
				continue
			}
			progress.applyTo(c)
			if c.Finished() {
				m.earnedBadges[c.ID] = true
			}
			if c.CanFinish() {
				return &idleBadge{user: user, campaign: c}, nil
			}
		}
	}
	return nil, nil
}

// applyTo applies the progress to the drops of a channel badge.
func (r channelProgressResponse) applyTo(c *model.Campaign) {
	for _, data := range r.Campaigns {
		if data.ID != c.ID {
			continue
		}
		for _, group := range data.RewardGroups {
			if d := c.Drop(group.ID); d != nil {
				d.ApplyRewardProgress(group.Self, 0)
			}
		}
	}
}
