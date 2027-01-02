package settings

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	raw := `{"priorityMode": "nonsense", "exclude": ["b", "a", "b"],
		"pointsChannels": [{"id": 1, "login": "one", "streak": false}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.PriorityMode != EndingSoonest {
		t.Errorf("priority mode = %q", s.PriorityMode)
	}
	if strings.Join(s.Exclude, ",") != "a,b" {
		t.Errorf("exclude = %v", s.Exclude)
	}
	if !s.MineBadges {
		t.Error("defaults lost")
	}
	o := s.PointsOptions(1)
	if o.Login != "one" || !o.Points || o.Streak || !o.Badge {
		t.Errorf("options = %+v", o)
	}
	if o := s.PointsOptions(2); !o.Points || !o.Streak || !o.Badge {
		t.Errorf("default options = %+v", o)
	}
}

func TestSaveUsesCamelCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := Default()
	s.PointsChannels = []PointsChannelOptions{NewPointsChannelOptions(ChannelEntry{ID: 5, Login: "five", AvatarURL: "https://a"})}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"mineBadges", "priorityMode", "pointsChannels", "badgeChannels"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("missing %s in %s", key, data)
		}
	}
	if fields["priorityMode"] != "endingSoonest" {
		t.Errorf("priorityMode = %v", fields["priorityMode"])
	}
	channel := fields["pointsChannels"].([]any)[0].(map[string]any)
	if channel["avatarUrl"] != "https://a" || channel["id"] != float64(5) || channel["points"] != true {
		t.Errorf("channel = %v", channel)
	}
}

func TestIdleBadgesNormalize(t *testing.T) {
	b := IdleBadges{
		Languages:    []string{"de", "EN", "xx", "DE", " zh_hk "},
		Tags:         []string{"#Vtuber", "vtuber", " ", "Cozy Stream", "a", "b", "c", "d"},
		ExcludedTags: []string{"#Loud", "loud", " ", "a", "b", "c", "d", "e"},
		Categories:   []string{" Art ", "Just Chatting", "art", ""},
		Collections:  []Collection{{Slug: "VTuber", Name: "VTubers"}, {Slug: "vtuber"}, {Slug: "a/b", Name: "x"}, {Slug: "djs"}},
	}
	b.Normalize()
	if got := strings.Join(b.Languages, ","); got != "DE,EN,ZH_HK" {
		t.Errorf("languages = %s", got)
	}
	if got := strings.Join(b.Tags, ","); got != "Vtuber,CozyStream,a,b,c" {
		t.Errorf("tags = %s", got)
	}
	if got := strings.Join(b.ExcludedTags, ","); got != "Loud,a,b,c,d,e" {
		t.Errorf("excluded tags = %s", got)
	}
	if got := strings.Join(b.Categories, ","); got != "Art,Just Chatting" {
		t.Errorf("categories = %s", got)
	}
	if want := []Collection{{"vtuber", "VTubers"}, {"djs", "djs"}}; !slices.Equal(b.Collections, want) {
		t.Errorf("collections = %v", b.Collections)
	}
	empty := IdleBadges{}
	if empty.Normalize(); empty.Collections == nil {
		t.Error("missing collections aren't an empty list")
	}
}

func TestStartedBadges(t *testing.T) {
	now := time.Now()
	s := Default()
	for id, endsAt := range map[string]time.Time{"ended": now.Add(-time.Hour), "a": now.Add(time.Hour), "b": now.Add(time.Hour)} {
		if !s.AddStartedBadge(StartedBadge{CampaignID: id, EndsAt: endsAt}) {
			t.Errorf("%s wasn't added", id)
		}
	}
	if s.AddStartedBadge(StartedBadge{CampaignID: "a", EndsAt: now.Add(time.Hour)}) {
		t.Error("a was added twice")
	}
	s.DropEndedBadges(now)
	s.RemoveStartedBadge("b")
	if len(s.StartedBadges) != 1 || s.StartedBadges[0].CampaignID != "a" {
		t.Errorf("started badges = %v, want only a", s.StartedBadges)
	}
}

func TestSortedSet(t *testing.T) {
	set := SortedSet([]string{"c", "a"})
	if !Add(&set, "b") || Add(&set, "b") || strings.Join(set, "") != "abc" || !Contains(set, "c") {
		t.Errorf("set = %v", set)
	}
	if !Remove(&set, "a") || Contains(set, "a") {
		t.Errorf("set = %v", set)
	}
}
