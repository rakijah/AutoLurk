package miner

import (
	"context"
	"fmt"
	"slices"
	"strings"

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

// RecommendedCollections returns the collections Twitch recommends to the account. Call it without the lock.
func (m *Miner) RecommendedCollections(ctx context.Context) ([]settings.Collection, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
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

type collectionStream struct {
	Game        *model.GameData `json:"game"`
	Tags        []streamTag     `json:"freeformTags"`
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
	matching := 0
	for _, tag := range idle.Tags {
		if slices.ContainsFunc(c.Tags, func(t streamTag) bool { return strings.EqualFold(t.Name, tag) }) {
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
