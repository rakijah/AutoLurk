package miner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

type collectionData struct {
	Slug string `json:"slug"`
	Name *struct {
		Title string `json:"fallbackLocalizedTitle"`
	} `json:"name"`
}

func (d collectionData) entry() settings.Collection {
	c := settings.Collection{Slug: d.Slug, Name: d.Slug}
	if d.Name != nil && d.Name.Title != "" {
		c.Name = d.Name.Title
	}
	return c
}

type recommendedCollectionsData struct {
	Shelves *struct {
		Edges []struct {
			Node *struct {
				Title *struct {
					Tokens []struct {
						// Other kinds of nodes have no slug.
						Node *collectionData `json:"node"`
					} `json:"localizedTitleTokens"`
				} `json:"title"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"shelves"`
}

func (d recommendedCollectionsData) collections() []settings.Collection {
	out := []settings.Collection{}
	if d.Shelves == nil {
		return out
	}
	for _, e := range d.Shelves.Edges {
		if e.Node == nil || e.Node.Title == nil {
			continue
		}
		for _, t := range e.Node.Title.Tokens {
			if t.Node != nil && t.Node.Slug != "" {
				out = append(out, t.Node.entry())
			}
		}
	}
	return out
}

const (
	sitemapURL          = "https://www.twitch.tv/sitemapv2_index.xml.gz"
	maxSitemapSize      = 16 << 20
	collectionsLifetime = 24 * time.Hour
	collectionLookups   = 20
)

var (
	// The part of the sitemap that has the collections.
	sitemapPartRegex       = regexp.MustCompile(`https://www\.twitch\.tv/[^<\s]*_referred-p_[^<\s]*\.xml\.gz`)
	sitemapCollectionRegex = regexp.MustCompile(`<loc>https://www\.twitch\.tv/directory/collection/([^<\s/?]+)`)
)

// listedCollections are the collections in Twitch's sitemap.
type listedCollections struct {
	mu        sync.Mutex
	list      []settings.Collection
	fetchedAt time.Time
}

func (l *listedCollections) get(ctx context.Context, tw *twitch.Client) ([]settings.Collection, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.fetchedAt.IsZero() && time.Since(l.fetchedAt) < collectionsLifetime {
		return l.list, nil
	}
	list, err := fetchListedCollections(ctx, tw)
	if err != nil {
		return nil, err
	}
	l.list, l.fetchedAt = list, time.Now()
	return list, nil
}

func fetchListedCollections(ctx context.Context, tw *twitch.Client) ([]settings.Collection, error) {
	index, err := tw.WebGzip(ctx, sitemapURL, maxSitemapSize)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, part := range sitemapPartRegex.FindAllString(string(index), -1) {
		data, err := tw.WebGzip(ctx, part, maxSitemapSize)
		if err != nil {
			return nil, err
		}
		slugs = append(slugs, sitemapCollections(data)...)
	}
	if len(slugs) == 0 {
		return nil, errors.New("no collections in the sitemap")
	}
	var out []settings.Collection
	for _, part := range chunks(slugs, collectionLookups) {
		ops := make([]twitch.Op, len(part))
		for i, slug := range part {
			ops[i] = twitch.Collection.With(twitch.Vars{"slug": slug})
		}
		responses, err := tw.AnonymousGQL(ctx, ops...)
		if err != nil {
			return nil, err
		}
		for _, r := range responses {
			c, err := readCollection(r)
			if err != nil {
				return nil, err
			}
			if c != nil {
				out = append(out, *c)
			}
		}
	}
	slices.SortFunc(out, func(a, b settings.Collection) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

func sitemapCollections(sitemap []byte) []string {
	var out []string
	for _, match := range sitemapCollectionRegex.FindAllSubmatch(sitemap, -1) {
		if slug := settings.CollectionSlug(string(match[1])); slug != "" && !slices.Contains(out, slug) {
			out = append(out, slug)
		}
	}
	return out
}

// Collections returns the collections Twitch recommends to the account, followed by the others in its sitemap. It only
// fails if both are unavailable. Call it without the lock.
func (m *Miner) Collections(ctx context.Context) ([]settings.Collection, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	var recommended, listed []settings.Collection
	var recommendedErr, listedErr error
	var wg sync.WaitGroup
	// Without a login the request would wait for one.
	if m.Login.State().LoggedIn() {
		wg.Go(func() { recommended, recommendedErr = fetchRecommendedCollections(ctx, tw) })
	}
	wg.Go(func() { listed, listedErr = m.listedCollections.get(ctx, tw) })
	wg.Wait()
	if recommendedErr != nil {
		m.logf("Recommended collections unavailable: %v", recommendedErr)
	}
	if listedErr != nil {
		m.logf("Collections of the sitemap unavailable: %v", listedErr)
	}
	out := mergeCollections(recommended, listed)
	if len(out) == 0 {
		return nil, errors.Join(recommendedErr, listedErr)
	}
	return out, nil
}

// mergeCollections joins the lists. Only the first collection with a name is kept, as they couldn't be told apart.
func mergeCollections(lists ...[]settings.Collection) []settings.Collection {
	out := []settings.Collection{}
	for _, c := range slices.Concat(lists...) {
		if !slices.ContainsFunc(out, func(o settings.Collection) bool { return o.Slug == c.Slug || strings.EqualFold(o.Name, c.Name) }) {
			out = append(out, c)
		}
	}
	return out
}

func fetchRecommendedCollections(ctx context.Context, tw *twitch.Client) ([]settings.Collection, error) {
	responses, err := tw.GQL(ctx, twitch.RecommendedCollections)
	if err != nil {
		return nil, err
	}
	data, _ := twitch.Decode[recommendedCollectionsData](responses[0])
	return data.collections(), nil
}

// LookUpCollection returns nil if there is no collection with the slug. Call it without the lock.
func (m *Miner) LookUpCollection(ctx context.Context, slug string) (*settings.Collection, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	responses, err := tw.AnonymousGQL(ctx, twitch.Collection.With(twitch.Vars{"slug": slug}))
	if err != nil {
		return nil, err
	}
	return readCollection(responses[0])
}

func readCollection(response []byte) (*settings.Collection, error) {
	type data struct {
		Collection *collectionData `json:"browsableCollection"`
	}
	type failure struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if f, ok := twitch.Decode[failure](response); !ok || len(f.Errors) > 0 {
		return nil, &twitch.GQLError{Message: fmt.Sprintf("Collection lookup failed: %s", response)}
	}
	d, ok := twitch.Data[data](response)
	if !ok {
		return nil, &twitch.GQLError{Message: fmt.Sprintf("Collection lookup failed: %s", response)}
	}
	if d.Collection == nil {
		return nil, nil
	}
	c := d.Collection.entry()
	return &c, nil
}

type streamTag struct {
	Name string `json:"name"`
}

type streamTags []streamTag

func (t streamTags) has(name string) bool {
	return slices.ContainsFunc(t, func(tag streamTag) bool { return strings.EqualFold(tag.Name, name) })
}

type collectionStream struct {
	Game        *model.GameData `json:"game"`
	Tags        streamTags      `json:"freeformTags"`
	Broadcaster *struct {
		model.UserData `json:",inline"`
		Settings       *struct {
			Language string `json:"language"`
		} `json:"broadcastSettings"`
	} `json:"broadcaster"`
}

type collectionStreamsData struct {
	Collection *struct {
		Streams *struct {
			Edges []struct {
				Node *collectionStream `json:"node"`
			} `json:"edges"`
		} `json:"streams"`
	} `json:"browsableCollection"`
}

// users returns the channels that match the settings, which Twitch can't filter collections by.
func (d collectionStreamsData) users(s *settings.Settings) []model.UserData {
	if d.Collection == nil || d.Collection.Streams == nil {
		return nil
	}
	var out []model.UserData
	for _, e := range d.Collection.Streams.Edges {
		if e.Node != nil && e.Node.Broadcaster != nil && e.Node.matches(s) {
			out = append(out, e.Node.Broadcaster.UserData)
		}
	}
	return out
}

func (c *collectionStream) matches(s *settings.Settings) bool {
	idle := s.IdleBadges
	if len(idle.Languages) > 0 &&
		(c.Broadcaster.Settings == nil || !slices.Contains(idle.Languages, c.Broadcaster.Settings.Language)) {
		return false
	}
	if c.Game != nil && slices.ContainsFunc(s.Exclude, func(name string) bool { return strings.EqualFold(name, c.Game.Name) }) {
		return false
	}
	if slices.ContainsFunc(idle.ExcludedTags, c.Tags.has) {
		return false
	}
	matching := 0
	for _, tag := range idle.Tags {
		if c.Tags.has(tag) {
			matching++
		}
	}
	return matching == len(idle.Tags) || matching > 0 && !idle.MatchAllTags
}

func (t twitchIdle) recommendedCollections(ctx context.Context) ([]string, error) {
	data, err := t.m.gql1(ctx, twitch.RecommendedCollections)
	if err != nil {
		return nil, err
	}
	list, _ := twitch.Decode[recommendedCollectionsData](data)
	var out []string
	for _, c := range list.collections() {
		out = append(out, c.Slug)
	}
	return out, nil
}

func (t twitchIdle) collectionStreams(ctx context.Context, slugs []string) ([]model.UserData, error) {
	ops := make([]twitch.Op, len(slugs))
	for i, slug := range slugs {
		ops[i] = twitch.CollectionStreams.With(twitch.Vars{"slug": slug})
	}
	responses, err := t.m.gql(ctx, ops...)
	if err != nil {
		return nil, err
	}
	var out []model.UserData
	for _, r := range responses {
		data, _ := twitch.Decode[collectionStreamsData](r)
		out = append(out, data.users(t.m.Settings)...)
	}
	return out, nil
}

// idleCollections returns the slugs of the collections to search. The ones from the settings are also returned if
// looking up the recommended ones failed.
func (m *Miner) idleCollections(ctx context.Context, src idleSource) ([]string, error) {
	var slugs []string
	for _, c := range m.Settings.IdleBadges.Collections {
		slugs = append(slugs, c.Slug)
	}
	if !m.Settings.IdleBadges.RecommendedCollections {
		return slugs, nil
	}
	recommended, err := src.recommendedCollections(ctx)
	if err != nil {
		if !isGQLError(err) {
			return nil, err
		}
		m.logf("Recommended collections unavailable: %v", err)
		return slugs, err
	}
	for _, slug := range recommended {
		if !slices.Contains(slugs, slug) {
			slugs = append(slugs, slug)
		}
	}
	return slugs, nil
}
