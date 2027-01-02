package miner

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

type fakeIdle struct {
	t *testing.T
	// Channel IDs per category.
	live map[string][]int64
	// Channel IDs per collection.
	collections      map[string][]int64
	campaigns        map[int64]model.OwnedCampaign
	status           map[int64]string
	tags             map[int64]streamTags
	tagRequests      int
	minutes          int
	repeats          int
	progressErr      error
	blocked          map[string]bool
	offline          bool
	onStream         func()
	recommended      []string
	recommendedSlugs []string
	failing          map[string]error
	searched         []string
	requests         int
}

func (f *fakeIdle) users(_ context.Context, ids []int64) ([]model.UserData, error) {
	return idleUsers(ids...), f.failing["users"]
}

func (f *fakeIdle) recommendedCategories(context.Context) ([]string, error) {
	return f.recommended, f.failing["recommended"]
}

func (f *fakeIdle) streams(_ context.Context, categories []string) ([]model.UserData, error) {
	f.requests++
	f.searched = append(f.searched, categories...)
	var out []model.UserData
	for _, category := range categories {
		if err := f.failing[category]; err != nil {
			return nil, err
		}
		out = append(out, idleUsers(f.live[category]...)...)
	}
	return out, nil
}

func (f *fakeIdle) recommendedCollections(context.Context) ([]string, error) {
	return f.recommendedSlugs, f.failing["recommended collections"]
}

func (f *fakeIdle) collectionStreams(_ context.Context, slugs []string) ([]model.UserData, error) {
	f.requests++
	f.searched = append(f.searched, slugs...)
	var out []model.UserData
	for _, slug := range slugs {
		if err := f.failing[slug]; err != nil {
			return nil, err
		}
		out = append(out, idleUsers(f.collections[slug]...)...)
	}
	return out, nil
}

func (f *fakeIdle) streamTags(context.Context, []int64) (map[int64]streamTags, error) {
	f.tagRequests++
	return f.tags, f.failing["tags"]
}

func (f *fakeIdle) badges(_ context.Context, channelIDs []string) (ownedCampaignsResponse, error) {
	var out ownedCampaignsResponse
	if err := f.failing["badges "+channelIDs[0]]; err != nil {
		return out, err
	}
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
	if f.progressErr != nil {
		return out, f.progressErr
	}
	if status := f.status[channelID]; status != "" {
		id := f.campaigns[channelID].ID
		f.convert(map[string]any{"channelDropCampaignsProgress": []any{map[string]any{"id": id, "rewardGroups": []any{
			map[string]any{"id": "group-" + id, "self": map[string]any{"status": status, "currentMinutesWatched": f.minutes},
				"progressCriteria": map[string]any{"repeatableConfig": map[string]any{"repeatableTimes": f.repeats}}},
		}}}}, &out)
	}
	return out, nil
}

func (f *fakeIdle) playback(_ context.Context, login string) (playbackToken, error) {
	if f.blocked[login] {
		return playbackToken{Value: `{"authorization":{"forbidden":true,"reason":"CHANNEL_RESTRICTED_BANNED_USER"},"channel":"x"}`}, nil
	}
	return playbackToken{Value: `{"authorization":{"forbidden":false,"reason":""},"channel":"x"}`}, f.failing[login]
}

func (f *fakeIdle) stream(context.Context, *model.Channel) (*model.LiveStream, error) {
	if f.onStream != nil {
		f.onStream()
	}
	if f.offline {
		return nil, nil
	}
	return &model.LiveStream{BroadcastID: 1}, f.failing["stream"]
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
	f := &fakeIdle{t: t, minutes: 10, live: map[string][]int64{}, campaigns: map[int64]model.OwnedCampaign{}, status: map[int64]string{}, failing: map[string]error{}}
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
}

// fillers are categories without streams that fill up a request.
func fillers(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("Empty %d", i)
	}
	return out
}

func TestIdleBadgeSearchInParts(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Tags = []string{"a", "b"}
	m.Settings.IdleBadges.RecommendedCategories = true
	f := newFakeIdle(t, 1, 2)
	f.recommended = append(fillers(20), "Retro")
	f.recommended[15] = "Art"
	f.live = map[string][]int64{"Art": {1}, "Retro": {2}}
	if got := findIdle(t, m, f); got != 1 || f.requests != 2 || slices.Contains(f.searched, "Retro") {
		t.Errorf("channel = %d after %d requests for %q, want it to stop after the second one", got, f.requests, f.searched)
	}
}

func TestRecommendedCategories(t *testing.T) {
	var d recommendedCategoriesData
	data := `{"games":{"edges":[{"node":{"id":"1","name":"Art"}},{"node":null},{"node":{"id":"2","name":"Retro"}}]}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	if got := d.names(); !slices.Equal(got, []string{"Art", "Retro"}) {
		t.Errorf("categories = %q", got)
	}
	if got := (recommendedCategoriesData{}).names(); len(got) != 0 {
		t.Errorf("categories = %q without a list", got)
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
	m.Settings.IdleBadges.Categories = append(append([]string{"Art"}, fillers(idleStreamLists)...), "Retro")
	m.Settings.IdleBadges.RecommendedCategories = true
	f := newFakeIdle(t, 1)
	f.live["Retro"] = []int64{1}
	f.failing["recommended"] = &twitch.GQLError{Message: "failed"}
	f.failing["Art"] = &twitch.GQLError{Message: "failed"}
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want the search to go on after a failed request", got)
	}
	f.failing["Art"] = errors.New("no connection")
	if _, err := m.findIdleBadge(t.Context(), f); err == nil {
		t.Error("the connection error was lost")
	}
}

func TestIdleBadgeLookupFails(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = append(append([]string{"Art"}, fillers(idleStreamLists)...), "Retro")
	f := newFakeIdle(t, 1, 2)
	f.live = map[string][]int64{"Art": {1}, "Retro": {2}}
	f.failing["badges 1"] = &twitch.GQLError{Message: "failed"}
	if got := findIdle(t, m, f); got != 2 {
		t.Errorf("channel = %d, want the one of the next request", got)
	}
	delete(f.campaigns, 2)
	if _, err := m.findIdleBadge(t.Context(), f); err == nil {
		t.Error("the failed lookup counts as a search without a result")
	}
}

func TestIdleBadgeReportsFailedLookups(t *testing.T) {
	failed := &twitch.GQLError{Message: "failed"}
	for name, fail := range map[string]func(f *fakeIdle){
		"recommended": func(f *fakeIdle) { f.failing["recommended"] = failed },
		"streams":     func(f *fakeIdle) { f.failing["Art"] = failed },
		"progress":    func(f *fakeIdle) { f.live["Art"], f.progressErr = []int64{1}, failed },
		"playback":    func(f *fakeIdle) { f.live["Art"], f.failing["channel1"] = []int64{1}, failed },
	} {
		m := newTestMiner(t)
		m.Settings.IdleBadges.Categories = []string{"Art"}
		m.Settings.IdleBadges.RecommendedCategories = true
		f := newFakeIdle(t, 1)
		if badge, err := m.findIdleBadge(t.Context(), f); badge != nil || err != nil {
			t.Fatalf("found %v, %v without a live channel", badge, err)
		}
		fail(f)
		if badge, err := m.findIdleBadge(t.Context(), f); badge != nil || !isGQLError(err) {
			t.Errorf("%s: found %v, error = %v, want the failed lookup", name, badge, err)
		}
	}
}

func TestIdleBadgeRetriesFailedSearch(t *testing.T) {
	for _, failing := range []string{"badges 1", "Art", "stream"} {
		t.Run(failing, func(t *testing.T) {
			idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
				src.failing[failing] = &twitch.GQLError{Message: "failed"}
				m.idle.noOutsideSince = time.Now().Add(-idleDelay)
				if err := m.checkIdle(t.Context()); err == nil {
					t.Fatal("the search didn't fail")
				}
				delete(src.failing, failing)
				idleFor(t, m, idleRetryInterval-time.Minute)
				wantIdleChannel(t, m, 0)
				idleFor(t, m, 2*time.Minute)
				wantIdleChannel(t, m, 1)
			})
		})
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

func TestIdleBadgeSkipsBlocked(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Art"}
	m.Settings.AddStartedBadge(settings.StartedBadge{
		CampaignID: "1", Channel: settings.ChannelEntry{ID: 1, Login: "channel1"}, EndsAt: time.Now().Add(time.Hour),
	})
	f := newFakeIdle(t, 1, 2, 3, 4)
	f.live["Art"] = []int64{2, 3, 4}
	f.blocked = map[string]bool{"channel1": true, "channel2": true}
	f.failing["channel3"] = &twitch.GQLError{Message: "failed"}
	if got := findIdle(t, m, f); got != 4 {
		t.Errorf("channel = %d, want the first one that can be watched", got)
	}
	f.failing["channel4"] = errors.New("no connection")
	if _, err := m.findIdleBadge(t.Context(), f); err == nil {
		t.Error("the connection error was lost")
	}
}

func TestPlaybackForbidden(t *testing.T) {
	for _, value := range []string{"", "x", `{"channel":"x"}`, `{"authorization":{"forbidden":false,"reason":""}}`} {
		if _, forbidden := (playbackToken{Value: value}).forbidden(); forbidden {
			t.Errorf("%q counts as forbidden", value)
		}
	}
}

func TestIdleBadgeStreamRefused(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		ch := m.dropChannel
		m.streamRefused(ch)
		m.switchChannel()
		m.stopWatching()
		idleFor(t, m, idleCheckInterval)
		wantIdleChannel(t, m, 2)
		if m.stalled[ch.ID].After(time.Now()) {
			t.Error("the channel can't be watched for drops")
		}
	})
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

func TestIdleBadgeStartedWithExcludedTag(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Art"}
	m.Settings.IdleBadges.ExcludedTags = []string{"loud"}
	m.Settings.AddStartedBadge(settings.StartedBadge{
		CampaignID: "2", Channel: settings.ChannelEntry{ID: 2, Login: "channel2"}, EndsAt: time.Now().Add(time.Hour),
	})
	f := newFakeIdle(t, 1, 2)
	f.live["Art"] = []int64{1}
	f.tags = map[int64]streamTags{2: {{Name: "Loud"}}}
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want another one than the started one", got)
	}
	f.tags = map[int64]streamTags{2: {{Name: "Cozy"}}}
	if got := findIdle(t, m, f); got != 2 {
		t.Errorf("channel = %d, want the started one without the tag", got)
	}
	f.failing["tags"] = &twitch.GQLError{Message: "failed"}
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want the search to go on after the failed lookup", got)
	}
}

func TestIdleBadgeCanceledByExcludedTag(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		src.tags = map[int64]streamTags{1: {{Name: "Loud"}}}
		src.status[1] = "IN_PROGRESS"
		idleFor(t, m, idleDelay+time.Minute)
		trackFor(t, m, time.Minute)
		wantIdleChannel(t, m, 1)
		m.Settings.IdleBadges.ExcludedTags = []string{"loud"}
		src.failing["tags"] = &twitch.GQLError{Message: "failed"}
		m.ApplyIdleSettings()
		if err := m.trackIdleBadge(t.Context()); !isGQLError(err) {
			t.Errorf("error = %v, want the failed lookup", err)
		}
		wantIdleChannel(t, m, 1)
		delete(src.failing, "tags")
		trackFor(t, m, 2*idlePollInterval)
		wantIdleChannel(t, m, 0)
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)
		src.tagRequests = 0
		trackFor(t, m, 2*idlePollInterval)
		wantIdleChannel(t, m, 2)
		if src.tagRequests != 0 {
			t.Errorf("looked up the tags %d times without changed settings", src.tagRequests)
		}
		src.tags[2] = streamTags{{Name: "Quiet"}}
		m.Settings.IdleBadges.ExcludedTags = []string{"quiet"}
		m.ApplyIdleSettings()
		trackFor(t, m, watchInterval)
		wantIdleChannel(t, m, 0)
	})
}

func TestStreamTags(t *testing.T) {
	var d streamTagsData
	data := `{"users":[{"id":"1","stream":{"id":"5","freeformTags":[{"name":"Cozy"}]}},{"id":"2","stream":null},null]}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	if got := d.tags(); len(got) != 1 || !got[1].has("cozy") || got[1].has("loud") {
		t.Errorf("tags = %v", got)
	}
}

func TestIdleBadgeRenamedChannel(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.IdleBadges.Categories = []string{"Art"}
	m.Settings.AddStartedBadge(settings.StartedBadge{
		CampaignID: "2", Channel: settings.ChannelEntry{ID: 2, Login: "old"}, EndsAt: time.Now().Add(time.Hour),
	})
	f := newFakeIdle(t, 1, 2)
	badge, err := m.findIdleBadge(t.Context(), f)
	if err != nil || badge == nil || badge.user.Login != "channel2" {
		t.Fatalf("found %v, %v, want the channel under its new name", badge, err)
	}
	if login := m.Settings.StartedBadges[0].Channel.Login; login != "channel2" {
		t.Errorf("the started badge has the login %q", login)
	}
	f.failing["users"] = &twitch.GQLError{Message: "failed"}
	if badge, err := m.findIdleBadge(t.Context(), f); badge != nil || !isGQLError(err) {
		t.Errorf("found %v, %v, want the failed lookup", badge, err)
	}
	f.live["Art"] = []int64{1}
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want the search to go on after the failed lookup", got)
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

func TestRecommendedStreamsExcludedTags(t *testing.T) {
	var d recommendedStreamsData
	data := `{"game":{"streams":{"edges":[
		{"node":{"freeformTags":[{"name":"VTuber"},{"name":"Cozy"}],"broadcaster":{"id":"1","login":"one"}}},
		{"node":{"freeformTags":[{"name":"vtuber"}],"broadcaster":{"id":"2","login":"two"}}},
		{"node":{"freeformTags":null,"broadcaster":{"id":"3","login":"three"}}},
		{"node":{"broadcaster":null}},{"node":null}]}}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		excluded []string
		want     []int64
	}{
		{nil, []int64{1, 2, 3}},
		{[]string{"cozy"}, []int64{2, 3}},
		{[]string{"x", "Vtuber"}, []int64{3}},
	} {
		var got []int64
		for _, u := range d.users(tt.excluded) {
			got = append(got, int64(u.ID))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("without %v: channels = %v, want %v", tt.excluded, got, tt.want)
		}
	}
	if got := (recommendedStreamsData{}).users(nil); got != nil {
		t.Errorf("channels = %v without a category", got)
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

// idleTest runs f with a miner that has nothing to do and a badge on channels 1 and 2.
func idleTest(t *testing.T, f func(t *testing.T, m *Miner, src *fakeIdle)) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		src := newFakeIdle(t, 1, 2)
		src.live["Art"] = []int64{1, 2}
		m.idle.source = src
		m.lastUpdated = time.Now()
		m.Settings.IdleBadges = settings.IdleBadges{Enabled: true, Categories: []string{"Art"}}
		for id, c := range src.campaigns {
			c.StartAt = "2000-01-01T00:00:00Z"
			src.campaigns[id] = c
		}
		m.Do(func() { f(t, m, src) })
	})
}

// idleFor lets time pass with the checks of the idle loop and the switches they request.
func idleFor(t *testing.T, m *Miner, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		time.Sleep(idleCheckInterval)
		if err := m.checkIdle(t.Context()); err != nil {
			t.Fatal(err)
		}
		if m.requested == ChannelSwitch {
			m.requested = Idle
			m.switchChannel()
		}
	}
}

// trackFor lets time pass with the progress checks of the watch loop.
func trackFor(t *testing.T, m *Miner, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end) && m.isWatching(); {
		time.Sleep(watchInterval)
		if err := m.trackIdleBadge(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func wantIdleChannel(t *testing.T, m *Miner, id int64) {
	t.Helper()
	switch {
	case id == 0 && m.isWatching():
		t.Fatalf("watching %v, want nothing", m.Watched())
	case id != 0 && (m.dropChannel == nil || m.dropChannel.ID != id || m.dropReason != ReasonBadge):
		t.Fatalf("watching %v for %s, want channel %d for its badge", m.dropChannel, m.dropReason, id)
	}
}

func TestIdleBadgeStartsAfterDelay(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay-time.Minute)
		wantIdleChannel(t, m, 0)
		idleFor(t, m, 2*time.Minute)
		wantIdleChannel(t, m, 1)
		if m.status != "Earning a channel badge" || m.progress.drop == nil {
			t.Errorf("status = %q, progress = %v", m.status, m.progress.drop)
		}
	})
}

func TestDropOnBadgeChannelIsShown(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		drop := addDropChannel(t, m, 1, 5, false)
		m.channelsFetchedAt = time.Now()
		m.switchChannel()
		if m.dropWatching() != drop || m.progress.drop == nil || m.progress.drop.Campaign.IsChannelBadge {
			t.Errorf("watching %v, showing %v, want the drop", m.dropWatching(), m.progress.drop)
		}
	})
}

func TestSkipIdleTimer(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		runIdle(t, m)
		settle(m)
		wantIdleChannel(t, m, 0)
		// Left from a search before the timer started.
		m.idle.nextSearch = time.Now().Add(idleSearchInterval)
		if !m.IdleTimerRunning() || !m.SkipIdleTimer() {
			t.Fatal("the timer isn't running")
		}
		if m.IdleTimerRunning() || !m.SearchingIdleBadge() || m.SkipIdleTimer() {
			t.Error("the timer still runs, or the search isn't reported")
		}
		settle(m)
		wantIdleChannel(t, m, 1)
		if m.IdleTimerRunning() || m.SearchingIdleBadge() || m.SkipIdleTimer() {
			t.Error("the timer or the search is still reported with a badge found")
		}
	})
}

func TestSkipIdleTimerWithoutResult(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		src.live["Art"] = nil
		points := addPointsChannel(m, 8, false)
		m.next(ChannelSwitch)
		runIdle(t, m)
		settle(m)
		if !m.SkipIdleTimer() {
			t.Fatal("the timer isn't running next to a points channel")
		}
		settle(m)
		wantSlots(t, m, nil, Watched{points.Channel, ReasonPoints})
		if m.IdleTimerRunning() || m.SearchingIdleBadge() || len(src.searched) != 1 {
			t.Errorf("searched %d times, want once without a timer or search left", len(src.searched))
		}
	})
}

func TestIdleBadgeOnlyWhenAllowed(t *testing.T) {
	for name, block := range map[string]func(m *Miner){
		"off":     func(m *Miner) { m.Settings.IdleBadges.Enabled = false },
		"paused":  func(m *Miner) { m.Settings.Paused = true },
		"outside": func(m *Miner) { m.outside.addPoints(OutsideWatch{ChannelID: 9, Kind: OutsidePoints}) },
		"started": func(m *Miner) { m.lastUpdated = time.Time{} },
		"drop": func(m *Miner) {
			ch := model.UserChannel(9, "nine", "Nine")
			live(ch, 1)
			m.watch(ch, ReasonDrop, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
				block(m)
				if m.SkipIdleTimer() {
					t.Error("skipped a timer that isn't running")
				}
				idleFor(t, m, 20*time.Minute)
				if m.dropReason == ReasonBadge || len(src.searched) != 0 {
					t.Errorf("watching for %s after searching %v", m.dropReason, src.searched)
				}
			})
		})
	}
}

func TestIdleBadgeStopsForOutsideStream(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		m.outside.addPoints(OutsideWatch{ChannelID: 9, Kind: OutsidePoints})
		m.switchChannel()
		m.stopWatching()
		wantIdleChannel(t, m, 0)
		if m.idle.badge != nil || m.state != Idle {
			t.Errorf("badge = %v, state = %v", m.idle.badge, m.state)
		}
		idleFor(t, m, outsidePointsTimeout)
		m.expireOutside()
		idleFor(t, m, idleDelay-time.Minute)
		wantIdleChannel(t, m, 0)
		idleFor(t, m, 2*time.Minute)
		wantIdleChannel(t, m, 1)
	})
}

func TestIdleBadgeNextToPoints(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		first := addPointsChannel(m, 8, false)
		m.next(ChannelSwitch)
		m.switchChannel()
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		badge := m.dropChannel
		wantSlots(t, m, badge, Watched{first.Channel, ReasonPoints})

		second := addPointsChannel(m, 9, true)
		m.switchChannel()
		wantIdleChannel(t, m, 1)
		wantSlots(t, m, badge, Watched{second.Channel, ReasonStreak}, Watched{first.Channel, ReasonPoints})

		m.points.channels = nil
		listed := addPointsChannel(m, 1, false)
		m.switchChannel()
		wantIdleChannel(t, m, 1)
		wantSlots(t, m, badge, Watched{listed.Channel, ReasonPoints})
	})
}

func TestIdleBadgeSearchNextToPoints(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		first, second := addPointsChannel(m, 8, false), addPointsChannel(m, 9, false)
		points := []Watched{{first.Channel, ReasonPoints}, {second.Channel, ReasonPoints}}
		m.next(ChannelSwitch)
		runIdle(t, m)
		settle(m)
		wantSlots(t, m, nil, points...)
		if err := m.sleep(t.Context(), idleDelay+time.Minute); err != nil {
			t.Fatal(err)
		}
		wantIdleChannel(t, m, 1)
		wantSlots(t, m, m.dropChannel, points...)

		m.SkipIdleBadge("1")
		wantSlots(t, m, nil, points...)
		if !m.SearchingIdleBadge() {
			t.Error("the search isn't reported")
		}
		settle(m)
		wantIdleChannel(t, m, 2)
		wantSlots(t, m, m.dropChannel, points...)

		m.SkipIdleBadge("2")
		settle(m)
		wantSlots(t, m, nil, points...)
		if m.SearchingIdleBadge() {
			t.Error("the search is still reported without a result")
		}
	})
}

func TestIdleBadgeKeepsPointsForOutsideStream(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		points := addPointsChannel(m, 8, false)
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		m.outside.addPoints(OutsideWatch{ChannelID: 9, Kind: OutsidePoints})
		m.switchChannel()
		wantSlots(t, m, nil, Watched{points.Channel, ReasonPoints})
		if m.idle.badge != nil {
			t.Error("the badge was kept")
		}
	})
}

func TestIdleBadgeAfterDrop(t *testing.T) {
	for name, outside := range map[string]*OutsideWatch{
		"alone":        nil,
		"outside drop": {ChannelID: 9, Kind: OutsideDrop},
	} {
		t.Run(name, func(t *testing.T) {
			idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
				ch := model.UserChannel(8, "eight", "Eight")
				live(ch, 1)
				m.watch(ch, ReasonDrop, nil)
				m.setOutsideDrop(outside)
				idleFor(t, m, 20*time.Minute)

				m.stopWatching()
				m.state = ChannelsFetch
				idleFor(t, m, time.Minute)
				points := addPointsChannel(m, 7, false)
				m.watch(nil, ReasonNone, []Watched{{points.Channel, ReasonPoints}})
				m.next(ChannelSwitch)
				idleFor(t, m, time.Minute)
				if len(src.searched) != 0 {
					t.Fatal("searched while the next drop is looked up")
				}
				m.points.channels = nil
				m.stopWatching()
				m.state = Idle
				if outside != nil {
					idleFor(t, m, idleDelay-3*time.Minute)
					wantIdleChannel(t, m, 0)
					idleFor(t, m, 2*time.Minute)
				} else {
					idleFor(t, m, idleCheckInterval)
				}
				wantIdleChannel(t, m, 1)
			})
		})
	}
}

func TestIdleBadgeYieldsToDrop(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		// A listed channel badge is mined like a drop.
		listed := badgeCampaign(t, "listed")
		listed.StartAt = "2000-01-01T00:00:00Z"
		data, _ := model.ChannelBadgeCampaign(listed, model.UserData{ID: 7, Login: "seven"})
		c, err := model.NewCampaign(m.Settings, data, nil)
		if err != nil {
			t.Fatal(err)
		}
		ch := c.AllowedChannels[0]
		live(ch, 5)
		m.inventory = []*model.Campaign{c}
		m.channels[ch.ID] = ch
		m.channelList = []*model.Channel{ch}
		m.channelsFetchedAt = time.Now()
		m.updateWantedGames()
		m.switchChannel()
		if m.dropWatching() != ch || m.idle.badge != nil {
			t.Errorf("watching %v for %s, want the drop", m.dropChannel, m.dropReason)
		}
	})
}

func TestIdleBadgeTakenOverDuringSearch(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		src.onStream = func() { m.outside.addPoints(OutsideWatch{ChannelID: 9, Kind: OutsidePoints}) }
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 0)
		if m.idle.badge != nil {
			t.Error("the badge was kept")
		}
	})
}

func TestIdleBadgeSearchInterval(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		src.live["Art"] = nil
		idleFor(t, m, idleDelay+idleSearchInterval-2*time.Minute)
		if len(src.searched) != 1 {
			t.Errorf("searched %d times", len(src.searched))
		}
		m.ApplyIdleSettings()
		idleFor(t, m, time.Minute)
		if len(src.searched) != 2 {
			t.Errorf("searched %d times after the settings changed", len(src.searched))
		}
	})
}

func TestIdleBadgeProgress(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		var claimed []string
		m.hooks.DropClaimed = func(d *model.Drop) { claimed = append(claimed, d.ID) }
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		src.minutes = 0
		src.status[1] = "IN_PROGRESS"
		trackFor(t, m, time.Minute)
		if len(m.Settings.StartedBadges) != 0 {
			t.Error("a badge without minutes counts as started")
		}
		for src.minutes < 27 {
			src.minutes += 3
			trackFor(t, m, idlePollInterval)
			wantIdleChannel(t, m, 1)
		}
		if len(m.Settings.StartedBadges) != 1 || m.Settings.StartedBadges[0].Channel.ID != 1 {
			t.Errorf("started badges = %v", m.Settings.StartedBadges)
		}
		src.status[1] = "CLAIMED"
		trackFor(t, m, 2*idlePollInterval)
		wantIdleChannel(t, m, 0)
		if !slices.Equal(claimed, []string{"group-1"}) || len(m.Settings.StartedBadges) != 0 {
			t.Errorf("claimed = %v, started = %v", claimed, m.Settings.StartedBadges)
		}
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)
	})
}

func TestIdleBadgeStalls(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		trackFor(t, m, m.Intervals.StallTimeout())
		wantIdleChannel(t, m, 1)
		trackFor(t, m, 3*idlePollInterval)
		wantIdleChannel(t, m, 0)
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)
	})
}

func TestIdleBadgeGoesOffline(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		if got := m.trackedChannels(1); len(got) != 1 || got[0] != m.dropChannel {
			t.Errorf("tracked channels = %v", got)
		}
		m.setOffline(m.dropChannel)
		if m.requested != ChannelSwitch {
			t.Error("no switch was requested")
		}
		src.live["Art"] = []int64{2}
		delete(src.campaigns, 1)
		m.requested = Idle
		m.switchChannel()
		m.stopWatching()
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)
	})
}

func TestIdleBadgeTurnedOff(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, _ *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		m.Settings.IdleBadges.Enabled = false
		m.ApplyIdleSettings()
		if m.requested != ChannelSwitch {
			t.Fatal("no switch was requested")
		}
		m.switchChannel()
		if m.state != Idle || m.idle.badge != nil {
			t.Errorf("state = %v, badge = %v", m.state, m.idle.badge)
		}
	})
}

// watchToEnd watches the badge of channel 1 until all its minutes are done without Twitch giving it.
func watchToEnd(t *testing.T, m *Miner, src *fakeIdle) {
	t.Helper()
	idleFor(t, m, idleDelay+time.Minute)
	wantIdleChannel(t, m, 1)
	src.status[1], src.minutes = "IN_PROGRESS", 27
	trackFor(t, m, idlePollInterval)
	wantIdleChannel(t, m, 1)
	src.minutes = 30
	trackFor(t, m, idlePollInterval+watchInterval)
	wantIdleChannel(t, m, 0)
}

func countClaims(m *Miner) *int {
	claims := 0
	m.hooks.DropClaimed = func(*model.Drop) { claims++ }
	return &claims
}

func TestIdleBadgeGivenLater(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		claims := countClaims(m)
		watchToEnd(t, m, src)
		if len(m.idle.waiting) != 1 || len(m.Settings.StartedBadges) != 1 {
			t.Fatalf("waiting = %d, started = %d", len(m.idle.waiting), len(m.Settings.StartedBadges))
		}
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)

		src.status[1] = "CLAIMABLE"
		time.Sleep(rewardPollInterval)
		m.pollWaitingBadges(t.Context())
		if got := m.WaitingBadges(); len(got) != 1 || got[0].Drops[0].RewardStatus != model.RewardClaimable {
			t.Errorf("waiting badges = %v, want the one to claim", got)
		}
		src.status[1] = "CLAIMED"
		time.Sleep(rewardPollInterval)
		m.pollWaitingBadges(t.Context())
		m.pollWaitingBadges(t.Context())
		if *claims != 1 || len(m.idle.waiting) != 0 || !m.earnedBadges["1"] {
			t.Errorf("claims = %d, waiting = %d", *claims, len(m.idle.waiting))
		}
		wantIdleChannel(t, m, 2)
	})
}

func TestIdleBadgeGivenWhileStopped(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		claims := countClaims(m)
		watchToEnd(t, m, src)
		m.idle.waiting = nil
		clear(m.unclaimedRewards)
		src.status[1] = "CLAIMED"
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)
		if *claims != 1 || len(m.Settings.StartedBadges) != 0 {
			t.Errorf("claims = %d, started = %v", *claims, m.Settings.StartedBadges)
		}
	})
}

func TestIdleBadgeStallsWithoutAnswers(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		src.progressErr = errors.New("unavailable")
		for end := time.Now().Add(20 * time.Minute); time.Now().Before(end) && m.isWatching(); {
			time.Sleep(watchInterval)
			_ = m.trackIdleBadge(t.Context())
		}
		wantIdleChannel(t, m, 0)
		if !m.idle.skipped[1].After(time.Now()) {
			t.Error("the channel isn't skipped")
		}
	})
}

func TestIdleBadgeRepeats(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		src.repeats = 3
		watchToEnd(t, m, src)
		if m.earnedBadges["1"] || len(m.Settings.StartedBadges) != 1 {
			t.Errorf("earned = %v, started = %v, want it continued another day", m.earnedBadges["1"], m.Settings.StartedBadges)
		}
		src.minutes = 0
		if got := findIdle(t, m, src); got != 1 {
			t.Errorf("channel = %d, want the next repeat on channel 1", got)
		}
	})
}

func TestIdleBadgeRepeatStartsOver(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		src.repeats, src.minutes = 3, 20
		src.status[1] = "IN_PROGRESS"
		idleFor(t, m, idleDelay+time.Minute)
		trackFor(t, m, idlePollInterval)
		for src.minutes = 0; src.minutes < 18; src.minutes += 3 {
			trackFor(t, m, idlePollInterval)
			wantIdleChannel(t, m, 1)
		}
		trackFor(t, m, m.Intervals.StallTimeout()+3*idlePollInterval)
		wantIdleChannel(t, m, 0)
	})
}

func TestIdleBadgeLeavesUnfinishable(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		c := src.campaigns[1]
		c.EndAt = time.Now().Add(2 * time.Hour).Format(time.RFC3339)
		long := badgeCampaign(t, "long").RewardGroups[0]
		long.ProgressCriteria.Requirements.MinutesWatched = 600
		c.RewardGroups = append(c.RewardGroups, long)
		src.campaigns[1] = c
		claims := countClaims(m)
		idleFor(t, m, idleDelay+time.Minute)
		wantIdleChannel(t, m, 1)
		src.status[1] = "IN_PROGRESS"
		trackFor(t, m, idlePollInterval)
		wantIdleChannel(t, m, 1)
		src.status[1] = "CLAIMED"
		trackFor(t, m, idlePollInterval+watchInterval)
		wantIdleChannel(t, m, 0)
		if *claims != 1 {
			t.Errorf("claims = %d", *claims)
		}
		idleFor(t, m, time.Minute)
		wantIdleChannel(t, m, 2)
	})
}

// runIdle runs the idle loop and the steps it requests until the test ends.
func runIdle(t *testing.T, m *Miner) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	m.goRun(ctx, m.idleLoop)
	m.goRun(ctx, func(ctx context.Context) error {
		cleanup := false
		for {
			m.applyRequests()
			if _, err := m.step(ctx, &cleanup); err != nil {
				return err
			}
			if _, err := m.wait(ctx, &m.stateChange, 0); err != nil {
				return err
			}
		}
	})
}

// settle lets the other goroutines run until they wait, without time passing.
func settle(m *Miner) {
	m.mu.Unlock()
	synctest.Wait()
	m.lock()
}

func TestSkipIdleBadge(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		c := badgeCampaign(t, "3")
		c.StartAt = "2000-01-01T00:00:00Z"
		src.campaigns[3] = c
		src.live["Art"] = []int64{1, 2, 3}
		saves := 0
		m.hooks.ChannelsChanged = func() { saves++ }
		if m.SkipIdleBadge("1") {
			t.Error("skipped a badge while none is watched")
		}
		runIdle(t, m)
		if err := m.sleep(t.Context(), idleDelay+time.Minute); err != nil {
			t.Fatal(err)
		}
		wantIdleChannel(t, m, 1)
		if m.SkipIdleBadge("2") || saves != 0 {
			t.Error("skipped a badge that isn't watched")
		}
		wantIdleChannel(t, m, 1)
		m.Settings.AddStartedBadge(settings.StartedBadge{
			CampaignID: "1", Channel: settings.ChannelEntry{ID: 1, Login: "channel1"}, EndsAt: time.Now().Add(time.Hour),
		})

		for _, id := range []int64{1, 2} {
			if !m.SkipIdleBadge(idString(id)) {
				t.Fatalf("badge %d wasn't skipped", id)
			}
			wantIdleChannel(t, m, 0)
			if !m.SearchingIdleBadge() {
				t.Error("the search isn't reported")
			}
			settle(m)
			wantIdleChannel(t, m, id+1)
			if m.SearchingIdleBadge() {
				t.Error("the search is still reported with a badge found")
			}
		}
		if saves != 2 || len(m.Settings.StartedBadges) != 0 {
			t.Errorf("saves = %d, started = %v", saves, m.Settings.StartedBadges)
		}

		searched := len(src.searched)
		m.SkipIdleBadge("3")
		settle(m)
		wantIdleChannel(t, m, 0)
		if m.SearchingIdleBadge() {
			t.Error("the search is still reported without a result")
		}
		if err := m.sleep(t.Context(), idleSearchInterval-time.Minute); err != nil {
			t.Fatal(err)
		}
		wantIdleChannel(t, m, 0)
		if got := len(src.searched) - searched; got != 1 {
			t.Errorf("searched %d times without a badge left, want once", got)
		}
	})
}

func TestSkipIdleBadgeSearchesOn(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		c := badgeCampaign(t, "3")
		c.StartAt = "2000-01-01T00:00:00Z"
		src.campaigns[3] = c
		src.live["Art"] = []int64{1, 2, 3}
		runIdle(t, m)
		if err := m.sleep(t.Context(), idleDelay+time.Minute); err != nil {
			t.Fatal(err)
		}
		// Channel 2 went offline just now.
		lookups := 0
		src.onStream = func() {
			lookups++
			src.offline = lookups == 1
		}
		m.SkipIdleBadge("1")
		settle(m)
		wantIdleChannel(t, m, 3)

		src.failing["stream"] = &twitch.GQLError{Message: "failed"}
		src.live["Art"] = []int64{4}
		src.campaigns[4] = src.campaigns[3]
		m.SkipIdleBadge("3")
		settle(m)
		wantIdleChannel(t, m, 0)
		if m.SearchingIdleBadge() {
			t.Error("a finished search is still reported")
		}
	})
}

func TestIdleBadgeEarnedMovesOn(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		runIdle(t, m)
		if err := m.sleep(t.Context(), idleDelay+time.Minute); err != nil {
			t.Fatal(err)
		}
		wantIdleChannel(t, m, 1)
		src.status[1] = "CLAIMED"
		if err := m.trackIdleBadge(t.Context()); err != nil {
			t.Fatal(err)
		}
		wantIdleChannel(t, m, 0)
		settle(m)
		wantIdleChannel(t, m, 2)
	})
}

func TestIdleBadgeOfflineNextToPoints(t *testing.T) {
	idleTest(t, func(t *testing.T, m *Miner, src *fakeIdle) {
		var printed []string
		m.hooks.Output = func(s string) {
			if strings.Contains(s, "channel badge") && !strings.HasPrefix(s, "Watching") {
				printed = append(printed, s)
			}
		}
		points := addPointsChannel(m, 8, false)
		m.next(ChannelSwitch)
		runIdle(t, m)
		sleep := func(d time.Duration) {
			if err := m.sleep(t.Context(), d); err != nil {
				t.Fatal(err)
			}
		}
		sleep(idleDelay + time.Minute)
		wantIdleChannel(t, m, 1)

		src.live["Art"] = nil
		m.setOffline(m.dropChannel)
		sleep(3 * idleSearchInterval)
		wantSlots(t, m, nil, Watched{points.Channel, ReasonPoints})
		if len(printed) != 1 {
			t.Errorf("printed %q, want the missing badge once", printed)
		}
		src.failing["Art"] = &twitch.GQLError{Message: "failed"}
		sleep(idleSearchInterval + 2*idleRetryInterval)
		if len(printed) != 2 {
			t.Errorf("printed %q, want the failed search once", printed)
		}
		delete(src.failing, "Art")
		src.live["Art"] = []int64{2}
		sleep(idleRetryInterval + time.Minute)
		wantIdleChannel(t, m, 2)
	})
}
