package miner

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

type fakeIdle struct {
	t *testing.T
	// Channel IDs per category.
	live        map[string][]int64
	campaigns   map[int64]model.OwnedCampaign
	status      map[int64]string
	recommended []string
	failing     map[string]error
	searched    []string
}

func (f *fakeIdle) recommendedCategories(context.Context) ([]string, error) {
	return f.recommended, f.failing["recommended"]
}

func (f *fakeIdle) streams(_ context.Context, category string) ([]model.UserData, error) {
	f.searched = append(f.searched, category)
	return idleUsers(f.live[category]...), f.failing[category]
}

func (f *fakeIdle) badges(_ context.Context, channelIDs []string) (ownedCampaignsResponse, error) {
	var out ownedCampaignsResponse
	list := []map[string]any{}
	for _, s := range channelIDs {
		id, _ := strconv.ParseInt(s, 10, 64)
		if c, ok := f.campaigns[id]; ok {
			list = append(list, map[string]any{"channel": map[string]any{"id": s}, "campaigns": []model.OwnedCampaign{c}})
		}
	}
	f.convert(map[string]any{"channelOwnedDropCampaigns": list}, &out)
	return out, nil
}

func (f *fakeIdle) progress(_ context.Context, channelID int64) (channelProgressResponse, error) {
	var out channelProgressResponse
	if status := f.status[channelID]; status != "" {
		id := f.campaigns[channelID].ID
		f.convert(map[string]any{"channelDropCampaignsProgress": []any{map[string]any{"id": id, "rewardGroups": []any{
			map[string]any{"id": "group-" + id, "self": map[string]any{"status": status, "currentMinutesWatched": 10}},
		}}}}, &out)
	}
	return out, nil
}

func (f *fakeIdle) convert(from, to any) {
	f.t.Helper()
	data, err := json.Marshal(from)
	if err == nil {
		err = json.Unmarshal(data, to)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func idleUsers(ids ...int64) []model.UserData {
	var out []model.UserData
	for _, id := range ids {
		out = append(out, model.UserData{ID: twitch.Int(id), Login: fmt.Sprintf("channel%d", id)})
	}
	return out
}

// newFakeIdle has a watch badge on each of the channels.
func newFakeIdle(t *testing.T, badges ...int64) *fakeIdle {
	f := &fakeIdle{t: t, live: map[string][]int64{}, campaigns: map[int64]model.OwnedCampaign{}, status: map[int64]string{}, failing: map[string]error{}}
	for _, id := range badges {
		f.campaigns[id] = badgeCampaign(t, idString(id))
	}
	return f
}

func findIdle(t *testing.T, m *Miner, f *fakeIdle) int64 {
	t.Helper()
	f.searched = nil
	badge, err := m.findIdleBadge(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if badge == nil {
		return 0
	}
	return int64(badge.user.ID)
}

func TestIdleBadgeCategoryOrder(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Empty", "Art", "Retro"}
	f := newFakeIdle(t, 2, 3, 4)
	f.live = map[string][]int64{"Empty": {1}, "Art": {1, 3, 2}, "Retro": {4}}
	if got := findIdle(t, m, f); got != 3 {
		t.Errorf("channel = %d, want the first one with a badge", got)
	}
	if !slices.Equal(f.searched, []string{"Empty", "Art"}) {
		t.Errorf("searched %v, want it to stop at the first match", f.searched)
	}
}

func TestIdleBadgeCategories(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.Exclude = []string{"Retro"}
	m.Settings.IdleBadges.Categories = []string{"Art", "Retro"}
	f := newFakeIdle(t)
	f.recommended = []string{"art", "Chess", "retro"}
	findIdle(t, m, f)
	if !slices.Equal(f.searched, []string{"Art"}) {
		t.Errorf("searched %v without the recommended categories", f.searched)
	}
	m.Settings.IdleBadges.RecommendedCategories = true
	findIdle(t, m, f)
	if !slices.Equal(f.searched, []string{"Art", "Chess"}) {
		t.Errorf("searched %v with the recommended categories", f.searched)
	}
}

func TestIdleBadgeErrors(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Art", "Retro"}
	m.Settings.IdleBadges.RecommendedCategories = true
	f := newFakeIdle(t, 1)
	f.live["Retro"] = []int64{1}
	f.failing["recommended"] = &twitch.GQLError{Message: "failed"}
	f.failing["Art"] = &twitch.GQLError{Message: "failed"}
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want the search to go on after a failed category", got)
	}
	f.failing["Art"] = errors.New("no connection")
	if _, err := m.findIdleBadge(t.Context(), f); err == nil {
		t.Error("the connection error was lost")
	}
}

func TestIdleBadgeSkipsUnearnable(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Art"}
	f := newFakeIdle(t, 1, 2, 3, 4, 5, 6)
	f.live["Art"] = []int64{1, 2, 3, 4, 5, 6}

	sub := f.campaigns[1]
	sub.RewardGroups[0].ProgressCriteria.RequirementType = "SUB"
	short := f.campaigns[2]
	short.EndAt = time.Now().Add(20 * time.Minute).Format(time.RFC3339)
	f.campaigns[2] = short
	f.status[3] = "CLAIMED"
	m.stalled[4] = time.Now().Add(time.Minute)
	m.Settings.AddSeenBadge(settings.SeenBadge{CampaignID: "5", ChannelID: 5})

	if got := findIdle(t, m, f); got != 6 {
		t.Errorf("channel = %d, want 6", got)
	}
	if !m.earnedBadges["3"] {
		t.Error("the earned badge wasn't remembered")
	}
	// 10 of the 30 minutes are watched, so the rest fits.
	f.status[2] = "IN_PROGRESS"
	short.EndAt = time.Now().Add(25 * time.Minute).Format(time.RFC3339)
	f.campaigns[2] = short
	if got := findIdle(t, m, f); got != 2 {
		t.Errorf("channel = %d, want 2, whose remaining minutes fit", got)
	}
}

func TestIdleBadgeContinuesStarted(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Art"}
	m.Settings.AddStartedBadge(settings.StartedBadge{
		CampaignID: "2", Channel: settings.ChannelEntry{ID: 2, Login: "channel2"}, EndsAt: time.Now().Add(time.Hour),
	})
	f := newFakeIdle(t, 1, 2)
	f.live["Art"] = []int64{1}
	if got := findIdle(t, m, f); got != 2 || len(f.searched) != 0 {
		t.Errorf("channel = %d after searching %v, want the started badge without a search", got, f.searched)
	}
	// Twitch lists no badges of offline channels.
	delete(f.campaigns, 2)
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want another one while the started one is offline", got)
	}
}

func TestIdleStreamVars(t *testing.T) {
	s := settings.IdleBadges{Languages: []string{"DE"}, Tags: []string{"a", "b"}}
	tags := func(vars []twitch.Vars) [][]string {
		var out [][]string
		for _, v := range vars {
			options := v["options"].(twitch.Vars)
			if v["category"] != "Art" || !slices.Equal(options["broadcasterLanguages"].([]string), s.Languages) {
				t.Errorf("vars = %v", v)
			}
			list, _ := options["freeformTags"].([]string)
			out = append(out, list)
		}
		return out
	}
	equal := func(a, b [][]string) bool { return slices.EqualFunc(a, b, slices.Equal) }
	if got := tags(idleStreamVars(s, "Art")); !equal(got, [][]string{{"a"}, {"b"}}) {
		t.Errorf("any tag: %v", got)
	}
	s.MatchAllTags = true
	if got := tags(idleStreamVars(s, "Art")); !equal(got, [][]string{{"a", "b"}}) {
		t.Errorf("all tags: %v", got)
	}
	s.Tags = nil
	if got := tags(idleStreamVars(s, "Art")); !equal(got, [][]string{nil}) {
		t.Errorf("no tags: %v", got)
	}
}

func TestInterleave(t *testing.T) {
	var got []int64
	for _, u := range interleave([][]model.UserData{idleUsers(1, 2, 3), nil, idleUsers(4, 1, 5, 6)}) {
		got = append(got, int64(u.ID))
	}
	if !slices.Equal(got, []int64{1, 4, 2, 3, 5, 6}) {
		t.Errorf("got %v", got)
	}
}
