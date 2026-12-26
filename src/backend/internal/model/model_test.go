package model

import (
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/rakijah/autolurk/internal/settings"
)

func ts(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

func campaignJSON(t *testing.T) CampaignData {
	t.Helper()
	raw := `{
		"id": "c1", "name": "Spring Event", "status": "ACTIVE",
		"startAt": "` + ts(-time.Hour) + `", "endAt": "` + ts(48*time.Hour) + `",
		"accountLinkURL": "https://example.com/link",
		"game": {"id": "1234", "displayName": "Example Game", "slug": "example-game", "boxArtURL": "https://img/box-144x192.jpg"},
		"self": {"isAccountConnected": true},
		"allow": {"isEnabled": true, "channels": [{"id": "77", "name": "streamer", "displayName": "Streamer"}]},
		"timeBasedDrops": [
			{"id": "d1", "name": "First", "startAt": "` + ts(-time.Hour) + `", "endAt": "` + ts(48*time.Hour) + `",
			 "requiredMinutesWatched": 60,
			 "benefitEdges": [{"benefit": {"id": "b1", "name": "Hat", "distributionType": "DIRECT_ENTITLEMENT"}}],
			 "self": {"currentMinutesWatched": 15, "isClaimed": false}},
			{"id": "d2", "name": "Second", "startAt": "` + ts(-time.Hour) + `", "endAt": "` + ts(48*time.Hour) + `",
			 "requiredMinutesWatched": "120", "preconditionDrops": [{"id": "d1"}],
			 "benefitEdges": [{"benefit": {"id": "b2", "name": "Badge", "distributionType": "BADGE"}}]}
		]
	}`
	var d CampaignData
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestNewCampaign(t *testing.T) {
	s := settings.Default()
	c, err := NewCampaign(s, campaignJSON(t), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Game.ID != 1234 || c.Game.Name != "Example Game" || c.Game.Slug != "example-game" {
		t.Errorf("game = %+v", c.Game)
	}
	if c.ImageURL != "https://img/box.jpg" {
		t.Errorf("image = %q", c.ImageURL)
	}
	if !c.Linked || !c.Active() || len(c.AllowedChannels) != 1 || c.AllowedChannels[0].Login != "streamer" {
		t.Errorf("campaign = %+v", c)
	}
	if len(c.Drops) != 2 || c.Drops[1].RequiredMinutes != 120 {
		t.Fatalf("drops = %+v", c.Drops)
	}
	if got := c.Drops[0].CurrentMinutes(); got != 15 {
		t.Errorf("current minutes = %d", got)
	}
	if !c.HasBadgeOrEmote || !c.NeedsLink {
		t.Errorf("benefits: badge=%v link=%v", c.HasBadgeOrEmote, c.NeedsLink)
	}
	if got := c.Drops[1].TotalRequiredMinutes(); got != 180 {
		t.Errorf("total required = %d", got)
	}
	ch := UserChannel(77, "streamer", "Streamer")
	ch.Stream = &LiveStream{Game: &c.Game}
	if !c.CanEarn(ch, false) {
		t.Error("cannot earn on the allowed channel")
	}
	if c.CanEarn(UserChannel(78, "other", ""), true) {
		t.Error("can earn on a channel that isn't allowed")
	}
}

func TestClaimedFromInventory(t *testing.T) {
	data := campaignJSON(t).Shared()
	c, err := NewCampaign(settings.Default(), data, map[string]time.Time{"b1": time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Drops[0].IsClaimed || c.Drops[1].IsClaimed {
		t.Errorf("claimed = %v, %v", c.Drops[0].IsClaimed, c.Drops[1].IsClaimed)
	}
}

func TestMerge(t *testing.T) {
	listing := CampaignData{ID: "c1", Name: "Listed", Status: "ACTIVE", Game: &GameData{ID: 5, Name: "G"}}
	details := campaignJSON(t)
	merged := Merge(listing, details)
	if merged.Name != "Listed" || merged.StartAt != details.StartAt || len(merged.TimeBasedDrops) != 2 {
		t.Errorf("merged = %+v", merged)
	}
	if merged.Game.ID != 5 || merged.Game.Slug != "example-game" {
		t.Errorf("game = %+v", merged.Game)
	}
}

func TestSharedStripsSelf(t *testing.T) {
	d := campaignJSON(t)
	shared := d.Shared()
	if shared.Self != nil || shared.TimeBasedDrops[0].Self != nil {
		t.Error("account data left in the shared campaign")
	}
	if d.TimeBasedDrops[0].Self == nil {
		t.Error("Shared changed the original")
	}
}

func TestChannelBadgeCampaign(t *testing.T) {
	raw := `{"id": "o1", "name": "Watch badge", "brandName": "CREATOR_LED_BADGE_CAMPAIGN", "status": "ACTIVE",
		"startAt": "` + ts(-time.Hour) + `", "endAt": "` + ts(time.Hour) + `",
		"rewardGroups": [
			{"id": "g1", "progressCriteria": {"requirementType": "WATCH", "requirements": {"minutesWatched": 30}},
			 "rewards": [{"id": "r1", "name": "Badge", "distributionType": "BADGE"}]},
			{"id": "g2", "progressCriteria": {"requirementType": "SUBSCRIBE"}, "rewards": []}
		]}`
	var owned OwnedCampaign
	if err := json.Unmarshal([]byte(raw), &owned); err != nil {
		t.Fatal(err)
	}
	data, ok := ChannelBadgeCampaign(owned, UserData{ID: 42, Login: "creator", DisplayName: "Creator"})
	if !ok {
		t.Fatal("not converted")
	}
	if len(data.TimeBasedDrops) != 1 || data.Game.ID != -42 || data.Game.Name != "Creator channel badge" {
		t.Errorf("data = %+v", data)
	}
	c, err := NewCampaign(settings.Default(), data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsChannelBadge || c.Drops[0].RewardStatus != RewardInProgress {
		t.Errorf("campaign = %+v", c)
	}
}

func TestSitewideRewardCampaign(t *testing.T) {
	raw := `{"id": "r1", "name": "Quest", "isSitewide": true, "game": null,
		"startsAt": "` + ts(-time.Hour) + `", "endsAt": "` + ts(time.Hour) + `",
		"rewardGroups": [{"id": "g1", "unlockRequirements": {"minuteWatchedGoal": 15},
			"rewards": [{"id": "x", "name": "Emote", "thumbnailImage": {"image1xURL": "https://img"}}]}]}`
	var r RewardCampaign
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	data, ok := SitewideRewardCampaign(r)
	if !ok || data.Game == nil || int64(data.Game.ID) != JustChattingID || !data.IsReward {
		t.Fatalf("data = %+v, %v", data, ok)
	}
	r.Game = []byte(`{"id": "1"}`)
	if _, ok := SitewideRewardCampaign(r); ok {
		t.Error("converted a game reward campaign")
	}
}

func TestCreateSlug(t *testing.T) {
	for name, want := range map[string]string{
		"Tom Clancy's Rainbow Six Siege": "tom-clancys-rainbow-six-siege",
		"Pokémon Go":                     "pokémon-go",
		"  Just -- Chatting  ":           "just-chatting",
	} {
		if got := createSlug(name); got != want {
			t.Errorf("createSlug(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestApplyRewardProgress(t *testing.T) {
	c, err := NewCampaign(settings.Default(), campaignJSON(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := c.Drops[0]
	status := "IN_PROGRESS"
	d.ApplyRewardProgress(&RewardProgress{Status: &status, CurrentMinutesWatched: 90}, 0)
	if d.RewardStatus != RewardEarned || d.RealCurrentMinutes != 60 || d.IsClaimed {
		t.Errorf("drop = %+v", d)
	}
	status = "FULFILLED"
	d.ApplyRewardProgress(&RewardProgress{Status: &status}, 0)
	if !d.IsClaimed {
		t.Error("fulfilled drop isn't claimed")
	}
	d.ApplyRewardProgress(nil, 0)
	if d.RewardStatus != RewardLocked {
		t.Errorf("status = %v", d.RewardStatus)
	}
}

func TestApplyRepeatedRewardProgress(t *testing.T) {
	c, err := NewCampaign(settings.Default(), campaignJSON(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.IsReward = true
	d := c.Drops[0]
	now := time.Now().UTC()
	window := func(start time.Time) *RewardProgress {
		p := &RewardProgress{Status: new("IN_PROGRESS")}
		p.CurrentWindow = &ProgressWindow{start.Format(time.RFC3339), start.Add(24 * time.Hour).Format(time.RFC3339)}
		return p
	}

	p := window(now.Add(-time.Hour))
	p.CurrentMinutesWatched, p.GrantCount = 20, 1
	d.ApplyRewardProgress(p, 3)
	if d.RewardStatus != RewardInProgress || d.RealCurrentMinutes != 20 || d.RepeatsDone != 1 || d.Repeats != 3 {
		t.Errorf("day 2 in progress: %+v", d)
	}

	p.CurrentMinutesWatched, p.GrantCount = 60, 2
	d.ApplyRewardProgress(p, 3)
	if d.RewardStatus != RewardWaiting || d.RewardActive() || !d.NextRepeatAt.Equal(now.Add(23*time.Hour).Truncate(time.Second)) {
		t.Errorf("day 2 done: status %v, next %v", d.RewardStatus, d.NextRepeatAt)
	}
	if d.baseCanEarn() {
		t.Error("a reward done for the day can still be earned")
	}

	p = window(now.Add(-25 * time.Hour))
	p.CurrentMinutesWatched, p.GrantCount = 60, 2
	d.ApplyRewardProgress(p, 3)
	if d.RewardStatus != RewardInProgress || d.RealCurrentMinutes != 0 {
		t.Errorf("after the window: status %v, minutes %d", d.RewardStatus, d.RealCurrentMinutes)
	}

	p.NextEligibleAt = new(now.Add(time.Hour).Format(time.RFC3339))
	d.ApplyRewardProgress(p, 3)
	if d.RewardStatus != RewardWaiting {
		t.Errorf("before the next eligible time: status %v", d.RewardStatus)
	}
	d.NextRepeatAt = now.Add(-time.Minute)
	if !d.RewardActive() {
		t.Error("the next day opened, but the reward isn't active")
	}

	p.Status = new("CLAIMED")
	d.ApplyRewardProgress(p, 3)
	if !d.IsClaimed || d.Repeats != 0 {
		t.Errorf("claimed: %+v", d)
	}
}

func TestMinutesStayInRange(t *testing.T) {
	c := &Campaign{}
	watched := &Drop{Campaign: c, RequiredMinutes: 60, RealCurrentMinutes: 50}
	other := &Drop{Campaign: c, RequiredMinutes: 30, RealCurrentMinutes: 10}
	c.Drops = []*Drop{watched, other}
	watched.UpdateMinutes(20)
	if watched.RealCurrentMinutes != 20 || other.RealCurrentMinutes != 0 {
		t.Errorf("minutes = %d, %d, want 20, 0", watched.RealCurrentMinutes, other.RealCurrentMinutes)
	}
	watched.UpdateMinutes(60)
	if watched.RealCurrentMinutes != 60 || other.RealCurrentMinutes != 30 {
		t.Errorf("minutes = %d, %d, want 60, 30", watched.RealCurrentMinutes, other.RealCurrentMinutes)
	}
}

func TestMinutesOnlyMoveOpenDrops(t *testing.T) {
	c, err := NewCampaign(settings.Default(), campaignJSON(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, second := c.Drops[0], c.Drops[1]
	first.UpdateMinutes(40)
	if first.RealCurrentMinutes != 40 || second.RealCurrentMinutes != 0 {
		t.Errorf("minutes = %d, %d, want 40, 0 while the second drop is locked", first.RealCurrentMinutes, second.RealCurrentMinutes)
	}
	first.MarkClaimed()
	second.RealCurrentMinutes = 30
	second.UpdateMinutes(5)
	if first.RealCurrentMinutes != 60 || second.RealCurrentMinutes != 5 {
		t.Errorf("minutes = %d, %d, want 60, 5 after the first was claimed", first.RealCurrentMinutes, second.RealCurrentMinutes)
	}
	// Twitch's report wins over what is known about the drop.
	first.UpdateMinutes(50)
	if first.RealCurrentMinutes != 50 {
		t.Errorf("minutes = %d, want the reported 50", first.RealCurrentMinutes)
	}
}
