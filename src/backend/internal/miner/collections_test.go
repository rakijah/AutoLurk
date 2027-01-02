package miner

import (
	"encoding/json/v2"
	"errors"
	"slices"
	"testing"

	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

func TestIdleBadgeCollectionsAfterCategories(t *testing.T) {
	m := newTestMiner(t)
	idle := &m.Settings.IdleBadges
	idle.Categories = []string{"Art"}
	idle.Collections = []settings.Collection{{Slug: "djs"}, {Slug: "vtuber"}}
	f := newFakeIdle(t, 1, 2, 3)
	f.live = map[string][]int64{"Art": {1}}
	f.collections = map[string][]int64{"vtuber": {2}, "irl": {3}}
	f.recommendedSlugs = []string{"vtuber", "irl"}
	if got := findIdle(t, m, f); got != 1 || !slices.Equal(f.searched, []string{"Art"}) {
		t.Errorf("channel = %d after searching %q, want the one of the category", got, f.searched)
	}
	delete(f.live, "Art")
	if got := findIdle(t, m, f); got != 2 || !slices.Equal(f.searched, []string{"Art", "djs", "vtuber"}) {
		t.Errorf("channel = %d after searching %q, want the one of the listed collection", got, f.searched)
	}
	delete(f.collections, "vtuber")
	idle.RecommendedCollections = true
	if got := findIdle(t, m, f); got != 3 || !slices.Equal(f.searched, []string{"Art", "djs", "vtuber", "irl"}) {
		t.Errorf("channel = %d after searching %q, want the one of the recommended collection", got, f.searched)
	}
}

func TestIdleBadgeCollectionErrors(t *testing.T) {
	m := newTestMiner(t)
	idle := &m.Settings.IdleBadges
	idle.Categories = []string{"Art"}
	idle.Collections = []settings.Collection{{Slug: "vtuber"}}
	idle.RecommendedCollections = true
	f := newFakeIdle(t, 1)
	f.collections = map[string][]int64{"vtuber": {1}}
	failed := &twitch.GQLError{Message: "failed"}
	f.failing["Art"], f.failing["recommended collections"] = failed, failed
	if got := findIdle(t, m, f); got != 1 {
		t.Errorf("channel = %d, want the search to go on after failed requests", got)
	}
	delete(f.failing, "Art")
	delete(f.collections, "vtuber")
	if _, err := m.findIdleBadge(t.Context(), f); !isGQLError(err) {
		t.Errorf("error = %v, want the failed recommendations", err)
	}
	f.failing["vtuber"] = errors.New("no connection")
	if _, err := m.findIdleBadge(t.Context(), f); err == nil || isGQLError(err) {
		t.Errorf("error = %v, want the connection error", err)
	}
}

func TestCollectionStreamFilters(t *testing.T) {
	var d collectionStreamsData
	data := `{"browsableCollection":{"streams":{"edges":[
		{"node":{"game":{"name":"Art"},"freeformTags":[{"name":"VTuber"},{"name":"Cozy"}],
			"broadcaster":{"id":"1","login":"one","broadcastSettings":{"language":"EN"}}}},
		{"node":{"game":null,"freeformTags":[{"name":"vtuber"}],"broadcaster":{"id":"2","login":"two","broadcastSettings":{"language":"DE"}}}},
		{"node":{"game":{"name":"Slots"},"freeformTags":null,"broadcaster":{"id":"3","login":"three","broadcastSettings":null}}},
		{"node":{"broadcaster":null}},{"node":null}]}}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		idle    settings.IdleBadges
		exclude []string
		want    []int64
	}{
		"no filter":    {want: []int64{1, 2, 3}},
		"language":     {idle: settings.IdleBadges{Languages: []string{"EN", "FR"}}, want: []int64{1}},
		"any tag":      {idle: settings.IdleBadges{Tags: []string{"Vtuber", "cozy"}}, want: []int64{1, 2}},
		"all tags":     {idle: settings.IdleBadges{Tags: []string{"Vtuber", "cozy"}, MatchAllTags: true}, want: []int64{1}},
		"other tag":    {idle: settings.IdleBadges{Tags: []string{"x"}}},
		"excluded tag": {idle: settings.IdleBadges{ExcludedTags: []string{"x", "cozy"}}, want: []int64{2, 3}},
		"excluded tag of a matching stream": {
			idle: settings.IdleBadges{Tags: []string{"vtuber"}, ExcludedTags: []string{"cozy"}}, want: []int64{2},
		},
		"blacklist": {exclude: []string{"slots"}, want: []int64{1, 2}},
	} {
		var got []int64
		for _, u := range d.users(&settings.Settings{IdleBadges: tt.idle, Exclude: tt.exclude}) {
			got = append(got, int64(u.ID))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: channels = %v, want %v", name, got, tt.want)
		}
	}
	if got := (collectionStreamsData{}).users(&settings.Settings{}); got != nil {
		t.Errorf("channels = %v without a collection", got)
	}
}

func TestRecommendedCollections(t *testing.T) {
	var d recommendedCollectionsData
	data := `{"shelves":{"edges":[{"node":{"title":{"localizedTitleTokens":[{"node":{}},{"node":null}]}}},{"node":{"title":null}},
		{"node":{"title":{"localizedTitleTokens":[{"node":{"slug":"vtuber","name":{"fallbackLocalizedTitle":"VTubers"}}}]}}},
		{"node":{"title":{"localizedTitleTokens":[{"node":{"slug":"djs","name":null}}]}}}]}}`
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	want := []settings.Collection{{Slug: "vtuber", Name: "VTubers"}, {Slug: "djs", Name: "djs"}}
	if got := d.collections(); !slices.Equal(got, want) {
		t.Errorf("collections = %v", got)
	}
}

func TestSitemapCollections(t *testing.T) {
	index := `<sitemap><loc>https://www.twitch.tv/sitemapv2_x_channels_0.xml.gz</loc></sitemap>
		<sitemap><loc>https://www.twitch.tv/sitemapv2_x_referred-p_0.xml.gz</loc></sitemap>
		<sitemap><loc>https://example.com/sitemapv2_x_referred-p_1.xml.gz</loc></sitemap>`
	if got := sitemapPartRegex.FindAllString(index, -1); !slices.Equal(got, []string{"https://www.twitch.tv/sitemapv2_x_referred-p_0.xml.gz"}) {
		t.Errorf("parts = %q", got)
	}
	got := sitemapCollections([]byte(`<url><loc>https://www.twitch.tv/directory/collection/vtuber</loc></url>
		<url><loc>https://www.twitch.tv/directory/category/art</loc></url><url><loc>https://www.twitch.tv/directory/collection/djs</loc></url>
		<url><loc>https://www.twitch.tv/directory/collection/vtuber</loc></url>`))
	if !slices.Equal(got, []string{"vtuber", "djs"}) {
		t.Errorf("slugs = %q", got)
	}
}

func TestSearchTagNames(t *testing.T) {
	d, ok := twitch.Data[searchTagsData]([]byte(
		`{"data":{"searchFreeformTags":{"edges":[{"node":{"tagName":"Vtuber"}},{"node":null},{"node":{"tagName":"VtuberEN"}}]}}}`))
	if got := d.names(); !ok || !slices.Equal(got, []string{"Vtuber", "VtuberEN"}) {
		t.Errorf("tags = %q", got)
	}
}

func TestMergeCollections(t *testing.T) {
	got := mergeCollections(
		[]settings.Collection{{Slug: "vtuber", Name: "VTubers"}, {Slug: "artistic", Name: "Creative"}},
		[]settings.Collection{{Slug: "creative", Name: "creative"}, {Slug: "irl", Name: "IRL"}, {Slug: "vtuber", Name: "VTubers"}},
	)
	want := []settings.Collection{{Slug: "vtuber", Name: "VTubers"}, {Slug: "artistic", Name: "Creative"}, {Slug: "irl", Name: "IRL"}}
	if !slices.Equal(got, want) {
		t.Errorf("collections = %v", got)
	}
}

func TestReadCollection(t *testing.T) {
	c, err := readCollection([]byte(`{"data":{"browsableCollection":{"slug":"irl","name":{"fallbackLocalizedTitle":"IRL"}}}}`))
	if err != nil || c == nil || *c != (settings.Collection{Slug: "irl", Name: "IRL"}) {
		t.Errorf("got %v, %v", c, err)
	}
	if c, err := readCollection([]byte(`{"data":{"browsableCollection":null}}`)); c != nil || err != nil {
		t.Errorf("unknown collection: %v, %v", c, err)
	}
	if _, err := readCollection([]byte(`{"errors":[{"message":"service error"}],"data":{"browsableCollection":null}}`)); !isGQLError(err) {
		t.Errorf("failed lookup: %v", err)
	}
}
