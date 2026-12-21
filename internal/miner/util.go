package miner

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
)

// event is set until it is reset. It is guarded by the miner lock.
type event struct {
	ch    chan struct{}
	isSet bool
}

func (e *event) channel() <-chan struct{} {
	if e.ch == nil {
		e.ch = make(chan struct{})
	}
	return e.ch
}

func (e *event) set() {
	e.channel()
	if !e.isSet {
		close(e.ch)
		e.isSet = true
	}
}

func (e *event) reset() {
	if e.isSet {
		e.ch = make(chan struct{})
		e.isSet = false
	}
}

func chunks[T any](items []T, size int) [][]T {
	var out [][]T
	for i := 0; i < len(items); i += size {
		out = append(out, items[i:min(i+size, len(items))])
	}
	return out
}

// anonChunks sends the operations without the login, 20 per request and the requests in parallel.
func anonChunks(ctx context.Context, tw *twitch.Client, ops []twitch.Op) ([]jsontext.Value, error) {
	parts := chunks(ops, 20)
	results := make([][]jsontext.Value, len(parts))
	g, gctx := errgroup.WithContext(ctx)
	for i, part := range parts {
		g.Go(func() (err error) {
			results[i], err = tw.AnonymousGQL(gctx, part...)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var out []jsontext.Value
	for _, r := range results {
		out = append(out, r...)
	}
	return out, nil
}

func gameIndex(games []model.Game, g *model.Game) int {
	if g == nil {
		return -1
	}
	for i, wanted := range games {
		if wanted.ID == g.ID {
			return i
		}
	}
	return -1
}

func viewersOr(ch *model.Channel, fallback int) int {
	if v, ok := ch.Viewers(); ok {
		return v
	}
	return fallback
}

const maxInt = math.MaxInt

func remaining(total time.Duration, started time.Time) time.Duration {
	return max(total-time.Since(started), 0)
}

// fanOut runs f for 0..n-1 in parallel and returns the first error.
func fanOut(ctx context.Context, n int, f func(ctx context.Context, i int) error) error {
	g, gctx := errgroup.WithContext(ctx)
	for i := range n {
		g.Go(func() error { return f(gctx, i) })
	}
	return g.Wait()
}

func idString(id int64) string { return strconv.FormatInt(id, 10) }

func isGQLError(err error) bool {
	_, ok := errors.AsType[*twitch.GQLError](err)
	return ok
}

// decode reads a websocket message; ok is false if it isn't valid.
func decode[T any](message jsontext.Value) (v T, ok bool) {
	return v, json.Unmarshal(message, &v) == nil
}

func isAbsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.IsAbs()
}
