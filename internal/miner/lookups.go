package miner

import (
	"context"
	"fmt"
	"slices"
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
	op := twitch.SearchCategories.With(twitch.Vars{"query": query})
	// Twitch sometimes answers with empty data; a second try usually works.
	for attempt := 1; ; attempt++ {
		responses, err := tw.AnonymousGQL(ctx, op)
		if err != nil {
			return nil, err
		}
		var raw string
		if len(responses) > 0 {
			raw = string(responses[0])
			if data, ok := twitch.Data[searchCategoriesData](responses[0]); ok && data.Search != nil && data.Search.Edges != nil {
				out := []Category{}
				for _, e := range data.Search.Edges {
					if e.Node != nil {
						out = append(out, Category{Name: model.NewGame(*e.Node).Name, BoxArtURL: e.Node.BoxArtURL})
					}
				}
				return out, nil
			}
		}
		if attempt == 2 {
			return nil, &twitch.GQLError{Message: fmt.Sprintf("Category search failed: %s", raw)}
		}
	}
}
