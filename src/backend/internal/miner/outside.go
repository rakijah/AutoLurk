package miner

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
)

type OutsideKind string

const (
	OutsideDrop   OutsideKind = "drop"
	OutsidePoints OutsideKind = "points"
)

// OutsideWatch is a channel the account watches somewhere other than AutoLurk.
type OutsideWatch struct {
	ChannelID int64
	Login     string
	Name      string
	Kind      OutsideKind
	StreamUse
}

// StreamUse has what a stream doesn't count for, chosen in the browser extension.
type StreamUse struct {
	NoDrops  bool
	NoPoints bool
}

// ReportedStream is a stream a browser plays.
type ReportedStream struct {
	Login string
	StreamUse
}

const (
	// Watch points arrive about every 5 minutes, so this allows one round to be late.
	outsidePointsTimeout = 6 * time.Minute
	// Points can arrive a little after AutoLurk stops watching a channel.
	recentWatch = 7 * time.Minute
	// A page reload or a change of the channel ends a stream for a moment. The next one is reported after 10 seconds.
	reportedEndDelay = 12 * time.Second
	// A browser reports every 30 seconds while a stream is open.
	browserTimeout = 100 * time.Second
	// Points can arrive a little after a browser stops watching a channel.
	latePoints = time.Minute
)

type outsidePoints struct {
	watch OutsideWatch
	seen  time.Time
}

// reportedChannel is a channel reported by the browser extension.
type reportedChannel struct {
	watch   OutsideWatch
	endedAt time.Time // zero while a browser plays it
}

type browserReport struct {
	channels map[int64]StreamUse
	at       time.Time
}

// outsideWatching has the channels watched outside, noticed by their points or reported by browsers.
type outsideWatching struct {
	minerWatchedAt map[int64]time.Time
	points         map[int64]outsidePoints
	reported       map[int64]reportedChannel
	browsers       map[string]browserReport
	leftAt         map[int64]time.Time
	order          []int64
	drop           *OutsideWatch
}

func newOutsideWatching() outsideWatching {
	return outsideWatching{
		minerWatchedAt: map[int64]time.Time{},
		points:         map[int64]outsidePoints{},
		reported:       map[int64]reportedChannel{},
		browsers:       map[string]browserReport{},
		leftAt:         map[int64]time.Time{},
	}
}

func (o *outsideWatching) current() []OutsideWatch {
	var out []OutsideWatch
	if o.drop != nil {
		out = append(out, *o.drop)
	}
	for _, id := range o.order {
		out = append(out, o.watch(id))
	}
	return out
}

func (o *outsideWatching) watch(channelID int64) OutsideWatch {
	r, ok := o.reported[channelID]
	if !ok {
		return o.points[channelID].watch
	}
	w := r.watch
	if _, earning := o.points[channelID]; earning && w.NoPoints {
		// Another device watches it too.
		w.StreamUse = StreamUse{}
	}
	return w
}

// pointsCount is the number of points slots taken outside.
func (o *outsideWatching) pointsCount() int {
	n := 0
	for _, id := range o.order {
		if o.takesPoints(id) {
			n++
		}
	}
	return n
}

func (o *outsideWatching) takesPoints(channelID int64) bool {
	return o.isWatched(channelID) && !o.watch(channelID).NoPoints
}

// takesDrop is true while a stream outside can stall the drops of AutoLurk.
func (o *outsideWatching) takesDrop() bool {
	return slices.ContainsFunc(o.order, func(id int64) bool { return !o.watch(id).NoDrops })
}

// reservesDrop is true while a stream is only watched for its drops, which mining another one could stall.
func (o *outsideWatching) reservesDrop() bool {
	return slices.ContainsFunc(o.order, func(id int64) bool {
		w := o.watch(id)
		return w.NoPoints && !w.NoDrops
	})
}

func (o *outsideWatching) isWatched(channelID int64) bool { return slices.Contains(o.order, channelID) }

// add returns true if the channel wasn't known to be watched outside yet.
func (o *outsideWatching) add(channelID int64) bool {
	if o.isWatched(channelID) {
		return false
	}
	o.order = append(o.order, channelID)
	return true
}

func (o *outsideWatching) minerWatched(channelID int64) { o.minerWatchedAt[channelID] = time.Now() }

func (o *outsideWatching) minerWatchedRecently(channelID int64) bool {
	at, ok := o.minerWatchedAt[channelID]
	return ok && time.Since(at) < recentWatch
}

// addPoints returns true if the channel wasn't known to earn points outside yet.
func (o *outsideWatching) addPoints(w OutsideWatch) bool {
	if at, ok := o.leftAt[w.ChannelID]; ok && time.Since(at) < latePoints {
		return false
	}
	known := o.takesPoints(w.ChannelID)
	o.points[w.ChannelID] = outsidePoints{watch: w, seen: time.Now()}
	o.add(w.ChannelID)
	return !known
}

func (o *outsideWatching) inBrowser(channelID int64) bool {
	for _, b := range o.browsers {
		if _, ok := b.channels[channelID]; ok {
			return true
		}
	}
	return false
}

// updateUse sets what the reported channels count for. A channel in several browsers counts for what any of them does.
func (o *outsideWatching) updateUse() {
	for id, r := range o.reported {
		use := StreamUse{NoDrops: true, NoPoints: true}
		for _, b := range o.browsers {
			if u, ok := b.channels[id]; ok {
				use.NoDrops = use.NoDrops && u.NoDrops
				use.NoPoints = use.NoPoints && u.NoPoints
			}
		}
		if !o.inBrowser(id) || use == r.watch.StreamUse {
			continue
		}
		if use.NoPoints && !r.watch.NoPoints {
			// The points so far came from this stream.
			o.ignorePoints(id)
		}
		r.watch.StreamUse = use
		o.reported[id] = r
	}
}

// ignorePoints forgets the points of a channel, including those that arrive late.
func (o *outsideWatching) ignorePoints(channelID int64) {
	delete(o.points, channelID)
	o.leftAt[channelID] = time.Now()
}

// report sets the channels a browser plays. It returns the new ones and whether any ended.
func (o *outsideWatching) report(browser string, watches []OutsideWatch) (added []OutsideWatch, ended bool) {
	previous := o.browsers[browser].channels
	delete(o.browsers, browser)
	if len(watches) > 0 {
		b := browserReport{channels: map[int64]StreamUse{}, at: time.Now()}
		for _, w := range watches {
			b.channels[w.ChannelID] = w.StreamUse
			w.StreamUse = o.reported[w.ChannelID].watch.StreamUse
			o.reported[w.ChannelID] = reportedChannel{watch: w}
			if !b.channels[w.ChannelID].NoPoints {
				delete(o.leftAt, w.ChannelID)
			}
			if o.add(w.ChannelID) {
				added = append(added, w)
			}
		}
		o.browsers[browser] = b
	}
	o.updateUse()
	for id := range previous {
		if r, ok := o.reported[id]; ok && !o.inBrowser(id) {
			r.endedAt = time.Now()
			o.reported[id] = r
			ended = true
		}
	}
	return added, ended
}

// reportedLogin finds a channel that is already reported.
func (o *outsideWatching) reportedLogin(login string) (OutsideWatch, bool) {
	for _, r := range o.reported {
		if r.watch.Login == login {
			return r.watch, true
		}
	}
	return OutsideWatch{}, false
}

// setDrop returns true if the drop channel changed.
func (o *outsideWatching) setDrop(w *OutsideWatch) bool {
	var before, after int64
	if o.drop != nil {
		before = o.drop.ChannelID
	}
	if w != nil {
		after = w.ChannelID
	}
	if (o.drop == nil) == (w == nil) && before == after {
		return false
	}
	o.drop = w
	return true
}

// expire returns the channels no longer watched outside.
func (o *outsideWatching) expire() []OutsideWatch {
	maps.DeleteFunc(o.leftAt, func(_ int64, at time.Time) bool { return time.Since(at) >= latePoints })
	maps.DeleteFunc(o.browsers, func(_ string, b browserReport) bool { return time.Since(b.at) >= browserTimeout })
	o.updateUse()
	var expired []OutsideWatch
	o.order = slices.DeleteFunc(o.order, func(id int64) bool {
		w := o.watch(id)
		if r, ok := o.reported[id]; ok {
			switch {
			case !r.endedAt.IsZero():
				if time.Since(r.endedAt) >= reportedEndDelay {
					delete(o.reported, id)
					o.ignorePoints(id)
				}
			case !o.inBrowser(id):
				// The browser went silent, so only the points can tell.
				delete(o.reported, id)
			}
		}
		if p, ok := o.points[id]; ok && time.Since(p.seen) >= outsidePointsTimeout {
			delete(o.points, id)
		}
		_, reported := o.reported[id]
		_, earning := o.points[id]
		if reported || earning {
			return false
		}
		expired = append(expired, w)
		return true
	})
	return expired
}

// OutsideWatching lists the channels watched outside AutoLurk. Call it within View.
func (m *Miner) OutsideWatching() []OutsideWatch { return m.outside.current() }

// DropPausedOutside is true while drops stall because a stream open outside AutoLurk takes the
// account's only drop slot. Call it within View.
func (m *Miner) DropPausedOutside() bool {
	return m.dropWatching() != nil && m.pausedOutside && m.outside.takesDrop()
}

type liveUsersData struct {
	Users []*struct {
		model.UserData
		Stream *struct {
			ID twitch.Int `json:"id"`
		} `json:"stream"`
	} `json:"users"`
}

// ReportWatching sets the channels a browser of the account plays. Call it without the lock.
func (m *Miner) ReportWatching(ctx context.Context, browser string, streams []ReportedStream) {
	// Reports are applied in the order they arrive, although some need a lookup.
	m.reporting.Lock()
	defer m.reporting.Unlock()
	var watches []OutsideWatch
	var unknown []string
	uses := map[string]StreamUse{}
	m.View(func() {
		for _, s := range streams {
			uses[s.Login] = s.StreamUse
			if w, ok := m.outside.reportedLogin(s.Login); ok {
				w.StreamUse = s.StreamUse
				watches = append(watches, w)
			} else {
				unknown = append(unknown, s.Login)
			}
		}
	})
	users, err := m.lookUpLive(ctx, unknown)
	m.Do(func() {
		if err != nil && !errors.Is(err, errNotRunning) {
			m.logf("Lookup of reported channels failed: %v", err)
		}
		for _, u := range users {
			m.setAvatar(u.Login, u.ProfileImageURL)
			watches = append(watches, OutsideWatch{
				ChannelID: int64(u.ID), Login: u.Login, Name: u.DisplayName, Kind: OutsidePoints, StreamUse: uses[u.Login],
			})
		}
		m.applyReport(browser, watches)
	})
}

func (m *Miner) applyReport(browser string, watches []OutsideWatch) {
	before := m.outside.current()
	added, ended := m.outside.report(browser, watches)
	m.resumePausedDrop()
	for _, w := range added {
		m.printf("%s is being watched outside AutoLurk", w.Name)
	}
	if !slices.Equal(m.outside.current(), before) {
		m.requestSwitch()
	}
	if ended && m.ctx != nil {
		m.goRun(m.ctx, func(ctx context.Context) error {
			if err := m.sleep(ctx, reportedEndDelay); err != nil {
				return err
			}
			if m.expireOutside() {
				m.requestSwitch()
			}
			return nil
		})
	}
}

// lookUpLive returns the users that are live. Call it without the lock.
func (m *Miner) lookUpLive(ctx context.Context, logins []string) ([]model.UserData, error) {
	if len(logins) == 0 {
		return nil, nil
	}
	tw, err := m.client()
	if err != nil {
		return nil, err
	}
	responses, err := tw.AnonymousGQL(ctx, twitch.LiveUsers.With(twitch.Vars{"logins": logins}))
	if err != nil || len(responses) == 0 {
		return nil, err
	}
	data, _ := twitch.Data[liveUsersData](responses[0])
	var live []model.UserData
	for _, u := range data.Users {
		if u != nil && u.Stream != nil {
			live = append(live, u.UserData)
		}
	}
	return live, nil
}
