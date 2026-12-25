package miner

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

func TestFailedStreamRequestIsNotRetried(t *testing.T) {
	var requests int
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	fail := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			requests++
			w.WriteHeader(status)
		}
	}
	mux.HandleFunc("/down", fail(http.StatusServiceUnavailable))
	mux.HandleFunc("/gone", fail(http.StatusNotFound))
	mux.HandleFunc("/chunk", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n" + srv.URL + "/down\n"))
	})
	closed := httptest.NewServer(nil)
	closed.Close()

	for name, tt := range map[string]struct {
		url      string
		requests int
	}{
		"server error":       {srv.URL + "/down", 1},
		"expired":            {srv.URL + "/gone", 1},
		"chunk server error": {srv.URL + "/chunk", 1},
		"no connection":      {closed.URL, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestMiner(t)
			m.tw = twitch.NewClient(twitch.AndroidApp, twitch.NewLogin(), &twitch.SessionStore{}, func(string) {})
			defer m.tw.Close()
			ch := model.UserChannel(1, "one", "One")
			live(ch, 100)
			stream := ch.Stream
			stream.StreamURL = tt.url
			requests = 0
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			m.Do(func() {
				if ok, _ := m.sendWatch(ctx, ch); ok {
					t.Error("counted as watched")
				}
			})
			if ctx.Err() != nil {
				t.Error("still waiting for the stream server")
			}
			if requests != tt.requests {
				t.Errorf("%d failing requests, want %d", requests, tt.requests)
			}
			if stream.StreamURL != "" {
				t.Error("the failed URL is used again")
			}
		})
	}
}

// testCampaign is an active campaign of the game with a badge for 60 minutes. A reward is in progress.
func testCampaign(t *testing.T, m *Miner, id string, gameID int64, reward bool) *model.Campaign {
	t.Helper()
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	c, err := model.NewCampaign(m.Settings, model.CampaignData{
		ID: id, Name: id, Status: "ACTIVE", IsReward: reward, StartAt: at(-time.Hour), EndAt: at(48 * time.Hour),
		Game:           &model.GameData{ID: twitch.Int(gameID), DisplayName: fmt.Sprintf("Game %d", gameID)},
		TimeBasedDrops: []model.DropData{{ID: id + "-drop", StartAt: at(-time.Hour), EndAt: at(48 * time.Hour), RequiredMinutesWatched: 60}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Drops[0].Benefits = []model.Benefit{{Type: model.BenefitBadge}}
	if reward {
		c.Drops[0].RewardStatus = model.RewardInProgress
	}
	m.inventory = append(m.inventory, c)
	m.campaigns[c.ID] = c
	m.drops[c.Drops[0].ID] = c.Drops[0]
	return c
}

func TestStatusCheckKeepsDrops(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.AvailableDropsCheck = true
	c := testCampaign(t, m, "c1", 5, false)
	ch := model.UserChannel(1, "one", "One")
	c.AllowedChannels = []*model.Channel{ch}
	user := func(broadcast, game int) *model.StreamUser {
		return &model.StreamUser{ID: 1, Stream: &model.StreamData{ID: twitch.Int(broadcast)},
			BroadcastSettings: &model.BroadcastSettings{Game: &model.GameData{ID: twitch.Int(game)}}}
	}
	for _, tt := range []struct {
		name      string
		user      *model.StreamUser
		available map[int64][]string
		want      bool
	}{
		{"drops looked up", user(100, 5), map[int64][]string{1: {"c1"}}, true},
		{"same stream", user(100, 5), nil, true},
		{"other game", user(100, 6), nil, false},
		{"looked up again", user(100, 5), map[int64][]string{1: {"c1"}}, true},
		{"no longer listed", user(100, 5), map[int64][]string{1: {}}, false},
		{"still not listed", user(100, 5), nil, false},
		{"listed again", user(100, 5), map[int64][]string{1: {"c1"}}, true},
		{"new stream", user(101, 5), nil, false},
	} {
		m.applyStatus(ch, tt.user, tt.available)
		if ch.DropsEnabled() != tt.want {
			t.Errorf("%s: drops enabled = %v, want %v", tt.name, ch.DropsEnabled(), tt.want)
		}
	}
}

func TestFailedDropsLookupKeepsDrops(t *testing.T) {
	m := newTestMiner(t)
	m.Settings.AvailableDropsCheck = true
	c := testCampaign(t, m, "c1", 5, false)
	ch := model.UserChannel(1, "one", "One")
	c.AllowedChannels = []*model.Channel{ch}
	user := model.StreamUser{ID: 1, Stream: &model.StreamData{ID: 100},
		BroadcastSettings: &model.BroadcastSettings{Game: &model.GameData{ID: 5}}}
	ch.Stream = m.nextStream(ch, user, map[int64][]string{1: {"c1"}})
	for response, want := range map[string]bool{
		`{"data":{"channel":{"id":"1","viewerDropCampaigns":[{"id":"c1"}]}}}`: true,
		`{"data":{"channel":{"id":"1","viewerDropCampaigns":null}}}`:          false,
		`{"errors":[{"message":"service timeout"}],"data":{"channel":null}}`:  true,
		`{"errors":[{"message":"service timeout"}]}`:                          true,
	} {
		stream := m.nextStream(ch, user, readAvailableDrops([]jsontext.Value{jsontext.Value(response)}))
		if stream.DropsEnabled != want {
			t.Errorf("%s: drops enabled = %v, want %v", response, stream.DropsEnabled, want)
		}
	}
}

func TestSearchFilters(t *testing.T) {
	for name, tt := range map[string]struct {
		reward, finished, drops bool
		want                    []bool
	}{
		"drops only":                {drops: true, want: []bool{true}},
		"reward only":               {reward: true, want: []bool{false}},
		"reward and drops":          {reward: true, drops: true, want: []bool{true, false}},
		"finished reward and drops": {reward: true, finished: true, drops: true, want: []bool{true}},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestMiner(t)
			testCampaign(t, m, "other", 6, true)
			if tt.reward {
				testCampaign(t, m, "reward", 5, true).Drops[0].IsClaimed = tt.finished
			}
			if tt.drops {
				testCampaign(t, m, "drops", 5, false)
			}
			if got := m.searchFilters(model.Game{ID: 5}); !slices.Equal(got, tt.want) {
				t.Errorf("filters = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNoProgressCheckAfterStop(t *testing.T) {
	closed := httptest.NewServer(nil)
	closed.Close()
	synctest.Test(t, func(t *testing.T) {
		m := newTestMiner(t)
		tw := twitch.NewClient(twitch.AndroidApp, twitch.NewLogin(), &twitch.SessionStore{}, func(string) {})
		defer tw.Close()
		ch := model.UserChannel(1, "one", "One")
		live(ch, 100)
		ch.Stream.StreamURL = closed.URL
		m.Do(func() {
			m.tw = tw
			m.watch(ch, ReasonPoints, nil, ReasonNone)
			m.lastPointsRefresh = time.Now()
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			m.lock()
			defer m.mu.Unlock()
			done <- m.watchLoop(ctx)
		}()
		time.Sleep(10 * time.Second)
		m.Do(func() {
			// Without a client, a request panics.
			m.tw = nil
			m.stopWatching()
		})
		time.Sleep(time.Minute)
		cancel()
		if err := <-done; err == nil {
			t.Error("the watch loop didn't stop")
		}
	})
}

func TestPreviousBadges(t *testing.T) {
	m := newTestMiner(t)
	add := func(id string, channel int64, badge bool) *model.Campaign {
		c := testCampaign(t, m, id, -channel, true)
		c.IsChannelBadge = badge
		c.AllowedChannels = []*model.Channel{model.UserChannel(channel, id, "")}
		return c
	}
	listed := add("listed", 1, true)
	add("removed", 2, true)
	add("other", 1, false)
	m.Settings.BadgeChannels = []settings.ChannelEntry{{ID: 1}}
	if got := m.previousBadges(); !slices.Equal(got, []*model.Campaign{listed}) {
		t.Errorf("kept %v, want only %v", got, listed)
	}
}

func TestFailedRewardLookupKeepsRewards(t *testing.T) {
	m := newTestMiner(t)
	reward := testCampaign(t, m, "reward", -1, true)
	testCampaign(t, m, "badge", -2, true).IsChannelBadge = true
	testCampaign(t, m, "drop", 5, false)
	for response, want := range map[string][]*model.Campaign{
		`{"rewardCampaignsAvailableToUser":null}`: {reward},
		`null`:                                  {reward},
		`{"rewardCampaignsAvailableToUser":[]}`: nil,
	} {
		if got := m.readRewardCampaigns(jsontext.Value(response)); !slices.Equal(got, want) {
			t.Errorf("%s: rewards = %v, want %v", response, got, want)
		}
	}
}

func TestPinnedRewardWaitsForNextRepeat(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(c *model.Campaign, d *model.Drop)
		pinned bool
		first  int64
	}{
		"in progress":       {func(_ *model.Campaign, d *model.Drop) { d.RewardStatus = model.RewardInProgress }, true, 5},
		"done for today":    {func(*model.Campaign, *model.Drop) {}, true, 6},
		"next time unknown": {func(_ *model.Campaign, d *model.Drop) { d.NextRepeatAt = time.Time{} }, true, 6},
		"next repeat open":  {func(_ *model.Campaign, d *model.Drop) { d.NextRepeatAt = time.Now().Add(-time.Minute) }, true, 5},
		"opens too late":    {func(_ *model.Campaign, d *model.Drop) { d.NextRepeatAt = d.EndsAt }, false, 6},
		"claimed":           {func(_ *model.Campaign, d *model.Drop) { d.IsClaimed = true }, false, 6},
		"ended":             {func(c *model.Campaign, _ *model.Drop) { c.EndsAt = time.Now().Add(-time.Minute) }, false, 6},
		"ignored":           {func(c *model.Campaign, _ *model.Drop) { c.Settings().IgnoredCampaigns = []string{c.ID} }, false, 6},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestMiner(t)
			testCampaign(t, m, "other", 6, false)
			c := testCampaign(t, m, "pinned", 5, true)
			m.Settings.PinnedCampaign = c.ID
			d := c.Drops[0]
			d.RewardStatus, d.NextRepeatAt = model.RewardWaiting, time.Now().Add(20*time.Hour)
			tt.change(c, d)
			m.updateWantedGames()
			if got := m.Settings.PinnedCampaign != ""; got != tt.pinned {
				t.Errorf("pinned = %v, want %v", got, tt.pinned)
			}
			if len(m.wantedGames) == 0 || m.wantedGames[0].ID != tt.first {
				t.Errorf("wanted games = %v, want %d first", m.wantedGames, tt.first)
			}
		})
	}
}

func TestReadOwnedCampaigns(t *testing.T) {
	const found = `{"data":{"channelOwnedDropCampaigns":[{"channel":{"id":"1"},"campaigns":[]}]}}`
	for name, tt := range map[string]struct {
		second string
		want   int
	}{
		"found":              {found, 2},
		"no badges":          {`{"data":{"channelOwnedDropCampaigns":[]}}`, 1},
		"partly failed":      {`{"errors":[{"message":"service timeout"}],"data":{"channelOwnedDropCampaigns":[{"channel":{"id":"2"}}]}}`, 2},
		"failed":             {`{"errors":[{"message":"service timeout"}],"data":{"channelOwnedDropCampaigns":null}}`, -1},
		"failed without any": {`{"errors":[{"message":"service timeout"}]}`, -1},
	} {
		got, err := readOwnedCampaigns([]jsontext.Value{jsontext.Value(found), jsontext.Value(tt.second)})
		if tt.want < 0 {
			if !isGQLError(err) {
				t.Errorf("%s: error = %v, want a GQL error", name, err)
			}
		} else if err != nil || len(got.Owned) != tt.want {
			t.Errorf("%s: %d channels, %v, want %d", name, len(got.Owned), err, tt.want)
		}
	}
}
