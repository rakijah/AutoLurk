package miner

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
)

type usersData struct {
	Users []*model.UserData `json:"users"`
}

// Category is a Twitch category, named like campaigns name their game.
type Category struct {
	Name      string
	BoxArtURL string
}

// client returns the Twitch client of the current run. Call it without the lock.
func (m *Miner) client() (*twitch.Client, error) {
	var tw *twitch.Client
	m.View(func() { tw = m.tw })
	if tw == nil {
		return nil, errNotRunning
	}
	return tw, nil
}

// LookUpUsers looks up users by ID. Call it without the lock.
func (m *Miner) LookUpUsers(ctx context.Context, ids []int64) ([]model.UserData, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	return lookUpUsers(ctx, tw, idStrings(ids), twitch.UsersByID, "ids")
}

// LookUpLogins looks up users by login. Call it without the lock.
func (m *Miner) LookUpLogins(ctx context.Context, logins []string) ([]model.UserData, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	return lookUpUsers(ctx, tw, logins, twitch.UsersByLogin, "logins")
}

// Follows returns the channels the account follows in Twitch's recommended order. Call it without the lock.
func (m *Miner) Follows(ctx context.Context) ([]model.UserData, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	var recommended, all []model.UserData
	var recommendedErr, allErr error
	var wg sync.WaitGroup
	wg.Go(func() { recommended, recommendedErr = fetchSideNavFollows(ctx, tw) })
	wg.Go(func() { all, allErr = fetchFollowPages(ctx, tw) })
	wg.Wait()
	if recommendedErr != nil && allErr != nil && len(all) == 0 {
		return nil, allErr
	}
	return mergeUsers(recommended, all), nil
}

func (m *Miner) lookUpUsers(ctx context.Context, ids []int64) ([]model.UserData, error) {
	tw := m.tw
	var users []model.UserData
	err := m.unlocked(ctx, func() (err error) {
		users, err = lookUpUsers(ctx, tw, idStrings(ids), twitch.UsersByID, "ids")
		return err
	})
	return users, err
}

func idStrings(ids []int64) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = idString(id)
	}
	return out
}

func lookUpUsers(ctx context.Context, tw *twitch.Client, keys []string, op twitch.Op, variable string) ([]model.UserData, error) {
	var distinct []string
	for _, k := range keys {
		if !slices.Contains(distinct, k) {
			distinct = append(distinct, k)
		}
	}
	var users []model.UserData
	for _, chunk := range chunks(distinct, 100) {
		query := op.With(twitch.Vars{variable: chunk})
		for attempt := 1; ; attempt++ {
			responses, err := tw.AnonymousGQL(ctx, query)
			if err != nil {
				return nil, err
			}
			if len(responses) > 0 {
				if data, ok := twitch.Data[usersData](responses[0]); ok && data.Users != nil {
					for _, u := range data.Users {
						if u != nil {
							users = append(users, *u)
						}
					}
					break
				}
			}
			if attempt == 3 {
				var raw string
				if len(responses) > 0 {
					raw = string(responses[0])
				}
				return nil, &twitch.GQLError{Message: "Channel lookup failed: " + raw}
			}
			if err := sleep(ctx, time.Duration(2*attempt)*time.Second); err != nil {
				return nil, err
			}
		}
	}
	return users, nil
}

type followsData struct {
	User *struct {
		Follows *struct {
			Edges []struct {
				Cursor string          `json:"cursor"`
				Node   *model.UserData `json:"node"`
			} `json:"edges"`
			PageInfo struct {
				HasNextPage bool `json:"hasNextPage"`
			} `json:"pageInfo"`
		} `json:"follows"`
	} `json:"currentUser"`
}

type sideNavData struct {
	SideNav *struct {
		Sections struct {
			Edges []struct {
				Node struct {
					ID      string `json:"id"`
					Content struct {
						Edges []struct {
							Node *struct {
								model.UserData
								Broadcaster *model.UserData `json:"broadcaster"`
								Game        *model.GameData `json:"game"`
							} `json:"node"`
						} `json:"edges"`
					} `json:"content"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"sections"`
	} `json:"sideNav"`
}

const (
	followedSection    = "provider-side-nav-followed-channels-1"
	recommendedSection = "provider-side-nav-recommended-streams-1"
)

// sideNavStream is a live channel in the sidebar.
type sideNavStream struct {
	user model.UserData
	game string
}

func (d sideNavData) liveFollowed() []sideNavStream { return d.streams(followedSection) }

func (d sideNavData) recommended() []sideNavStream { return d.streams(recommendedSection) }

// streams returns the live channels of a section.
func (d sideNavData) streams(id string) []sideNavStream {
	if d.SideNav == nil {
		return nil
	}
	var out []sideNavStream
	for _, section := range d.SideNav.Sections.Edges {
		if section.Node.ID != id {
			continue
		}
		for _, e := range section.Node.Content.Edges {
			if e.Node == nil || e.Node.Broadcaster == nil {
				continue
			}
			s := sideNavStream{user: *e.Node.Broadcaster}
			if e.Node.Game != nil {
				s.game = e.Node.Game.Name
			}
			out = append(out, s)
		}
	}
	return out
}

// followed returns the followed channels, live ones first. It returns false if the section is missing.
func (d sideNavData) followed() ([]model.UserData, bool) {
	if d.SideNav == nil {
		return nil, false
	}
	for _, section := range d.SideNav.Sections.Edges {
		if section.Node.ID != followedSection {
			continue
		}
		users := []model.UserData{}
		for _, e := range section.Node.Content.Edges {
			switch {
			case e.Node == nil:
			case e.Node.Broadcaster != nil:
				users = append(users, *e.Node.Broadcaster)
			case e.Node.Login != "":
				users = append(users, e.Node.UserData)
			}
		}
		return users, true
	}
	return nil, false
}

// mergeUsers returns the first users, then the second ones that aren't among them.
func mergeUsers(first, second []model.UserData) []model.UserData {
	out := make([]model.UserData, 0, max(len(first), len(second)))
	seen := map[twitch.Int]bool{}
	for _, u := range slices.Concat(first, second) {
		if !seen[u.ID] {
			seen[u.ID] = true
			out = append(out, u)
		}
	}
	return out
}

// fetchFollows returns the channels the account follows. Twitch may refuse the pages after the first; the sidebar,
// which has no pages, fills them in.
func fetchFollows(ctx context.Context, tw *twitch.Client) ([]model.UserData, error) {
	users, err := fetchFollowPages(ctx, tw)
	if err == nil || ctx.Err() != nil {
		return users, err
	}
	sideNav, navErr := fetchSideNavFollows(ctx, tw)
	if navErr != nil && len(users) == 0 {
		return nil, err
	}
	return mergeUsers(users, sideNav), nil
}

func fetchSideNavFollows(ctx context.Context, tw *twitch.Client) ([]model.UserData, error) {
	responses, err := tw.GQL(ctx, twitch.SideNav)
	if err != nil {
		return nil, err
	}
	if len(responses) > 0 {
		data, _ := twitch.Decode[sideNavData](responses[0])
		if users, ok := data.followed(); ok {
			return users, nil
		}
	}
	return nil, &twitch.GQLError{Message: "No followed channels in the sidebar response"}
}

// fetchFollowPages returns the follow list. With an error, it returns the channels before it.
func fetchFollowPages(ctx context.Context, tw *twitch.Client) ([]model.UserData, error) {
	users := []model.UserData{}
	cursor := ""
	for {
		op := twitch.FollowedChannels
		if cursor != "" {
			op = op.With(twitch.Vars{"after": cursor})
		}
		responses, err := tw.GQL(ctx, op)
		if err != nil {
			return users, err
		}
		var data followsData
		if len(responses) > 0 {
			data, _ = twitch.Decode[followsData](responses[0])
		}
		if data.User == nil || data.User.Follows == nil {
			return users, &twitch.GQLError{Message: "Empty follow list response"}
		}
		next := ""
		for _, e := range data.User.Follows.Edges {
			if e.Node != nil {
				users = append(users, *e.Node)
			}
			next = e.Cursor
		}
		if !data.User.Follows.PageInfo.HasNextPage || next == "" || next == cursor {
			return users, nil
		}
		cursor = next
	}
}

type searchCategoriesData struct {
	Search *struct {
		Edges []struct {
			Node *model.GameData `json:"node"`
		} `json:"edges"`
	} `json:"searchCategories"`
}

// SearchCategories looks up the categories matching a search. Call it without the lock.
func (m *Miner) SearchCategories(ctx context.Context, query string) ([]Category, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	data, err := search(ctx, tw, twitch.SearchCategories.With(twitch.Vars{"query": query}),
		func(d searchCategoriesData) bool { return d.Search != nil && d.Search.Edges != nil })
	if err != nil {
		return nil, err
	}
	out := []Category{}
	for _, e := range data.Search.Edges {
		if e.Node != nil {
			out = append(out, Category{Name: model.NewGame(*e.Node).Name, BoxArtURL: e.Node.BoxArtURL})
		}
	}
	return out, nil
}

type searchTagsData struct {
	Search *struct {
		Edges []struct {
			Node *struct {
				Name string `json:"tagName"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"searchFreeformTags"`
}

func (d searchTagsData) names() []string {
	out := []string{}
	for _, e := range d.Search.Edges {
		if e.Node != nil && e.Node.Name != "" {
			out = append(out, e.Node.Name)
		}
	}
	return out
}

// SearchTags looks up the stream tags matching a search. Call it without the lock.
func (m *Miner) SearchTags(ctx context.Context, query string) ([]string, error) {
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	data, err := search(ctx, tw, twitch.SearchTags.With(twitch.Vars{"query": query}),
		func(d searchTagsData) bool { return d.Search != nil && d.Search.Edges != nil })
	if err != nil {
		return nil, err
	}
	return data.names(), nil
}

// search sends a search without the login. valid reports whether the answer has a result list, which may be empty.
func search[T any](ctx context.Context, tw *twitch.Client, op twitch.Op, valid func(T) bool) (T, error) {
	var none T
	// Twitch sometimes answers with empty data; a second try usually works.
	for attempt := 1; ; attempt++ {
		responses, err := tw.AnonymousGQL(ctx, op)
		if err != nil {
			return none, err
		}
		var raw string
		if len(responses) > 0 {
			raw = string(responses[0])
			if data, ok := twitch.Data[T](responses[0]); ok && valid(data) {
				return data, nil
			}
		}
		if attempt == 2 {
			return none, &twitch.GQLError{Message: fmt.Sprintf("%s failed: %s", op.Name, raw)}
		}
	}
}
