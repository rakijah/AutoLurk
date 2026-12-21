package miner

import (
	"slices"
	"time"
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
}

const (
	// Watch points arrive about every 5 minutes, so this allows one round to be late.
	outsidePointsTimeout = 6 * time.Minute
	// Points can arrive a little after AutoLurk stops watching a channel.
	recentWatch = 7 * time.Minute
)

type outsidePoints struct {
	watch OutsideWatch
	seen  time.Time
}

type outsideWatching struct {
	minerWatchedAt map[int64]time.Time
	points         map[int64]outsidePoints
	order          []int64
	drop           *OutsideWatch
}

func newOutsideWatching() outsideWatching {
	return outsideWatching{minerWatchedAt: map[int64]time.Time{}, points: map[int64]outsidePoints{}}
}

func (o *outsideWatching) current() []OutsideWatch {
	var out []OutsideWatch
	if o.drop != nil {
		out = append(out, *o.drop)
	}
	for _, id := range o.order {
		out = append(out, o.points[id].watch)
	}
	return out
}

func (o *outsideWatching) pointsCount() int { return len(o.points) }

func (o *outsideWatching) isWatched(channelID int64) bool {
	_, ok := o.points[channelID]
	return ok
}

func (o *outsideWatching) minerWatched(channelID int64) { o.minerWatchedAt[channelID] = time.Now() }

func (o *outsideWatching) minerWatchedRecently(channelID int64) bool {
	at, ok := o.minerWatchedAt[channelID]
	return ok && time.Since(at) < recentWatch
}

// addPoints returns true if the channel wasn't known to be watched outside yet.
func (o *outsideWatching) addPoints(w OutsideWatch) bool {
	_, known := o.points[w.ChannelID]
	if !known {
		o.order = append(o.order, w.ChannelID)
	}
	o.points[w.ChannelID] = outsidePoints{watch: w, seen: time.Now()}
	return !known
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

// expire returns the channels no longer earning points outside.
func (o *outsideWatching) expire() []OutsideWatch {
	var expired []OutsideWatch
	for _, id := range o.order {
		if p := o.points[id]; time.Since(p.seen) >= outsidePointsTimeout {
			expired = append(expired, p.watch)
			delete(o.points, id)
		}
	}
	o.order = slices.DeleteFunc(o.order, func(id int64) bool { _, ok := o.points[id]; return !ok })
	return expired
}

// OutsideWatching lists the channels watched outside AutoLurk. Call it within View.
func (m *Miner) OutsideWatching() []OutsideWatch { return m.outside.current() }

// DropPausedOutside is true while drops stall because a stream open outside AutoLurk takes the
// account's only drop slot. Call it within View.
func (m *Miner) DropPausedOutside() bool { return m.pausedOutside && m.outside.pointsCount() > 0 }
