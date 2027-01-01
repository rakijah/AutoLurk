package miner

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

// Watching earns points about every 5 minutes.
const idlePointsStall = 20 * time.Minute

// idlePointsChannel is an unlisted channel that fills a free points slot.
type idlePointsChannel struct {
	channel  *model.Channel
	followed bool

	balance    int
	progressAt time.Time
}

type idlePointsState struct {
	source idlePointsSource
	// waitingSince is when AutoLurk started to look for outside streams.
	waitingSince time.Time
	nextSearch   time.Time
	// empty is the number of slots left empty since the last search.
	empty int
	// skipped are the channels to leave out of the search until the given time.
	skipped map[int64]time.Time
	// channels has the followed ones first.
	channels []*idlePointsChannel
	// message is the last printed search result, empty after a channel was found.
	message string
}

// idlePointsSource looks up what the search for channels to fill the points slots needs.
type idlePointsSource interface {
	sideNav(ctx context.Context) (sideNavData, error)
	// balances returns the points of the account by channel, leaving out channels without channel points.
	balances(ctx context.Context, logins []string) (map[int64]int, error)
	playback(ctx context.Context, login string) (playbackToken, error)
	// stream returns nil if the channel is offline.
	stream(ctx context.Context, ch *model.Channel) (*model.LiveStream, error)
}

var _ idlePointsSource = twitchIdle{}

func (t twitchIdle) sideNav(ctx context.Context) (sideNavData, error) {
	data, err := t.m.gql1(ctx, twitch.SideNav)
	if err != nil {
		return sideNavData{}, err
	}
	nav, _ := twitch.Decode[sideNavData](data)
	if nav.SideNav == nil {
		return nav, &twitch.GQLError{Message: "Empty sidebar response"}
	}
	return nav, nil
}

func (t twitchIdle) balances(ctx context.Context, logins []string) (map[int64]int, error) {
	out := map[int64]int{}
	for _, part := range chunks(logins, 20) {
		ops := make([]twitch.Op, len(part))
		for i, login := range part {
			ops[i] = twitch.ChannelPointsContext.With(twitch.Vars{"channelLogin": login})
		}
		responses, err := t.m.gql(ctx, ops...)
		if err != nil {
			return nil, err
		}
		for _, r := range responses {
			data, _ := twitch.Decode[pointsContextData](r)
			if id, balance, ok := data.enabledBalance(); ok {
				out[id] = balance
			}
		}
	}
	return out, nil
}

// idlePointsChannel returns the channel if it fills a points slot while idle.
func (m *Miner) idlePointsChannel(id int64) *model.Channel {
	for _, c := range m.idlePoints.channels {
		if c.channel.ID == id {
			return c.channel
		}
	}
	return nil
}

func (m *Miner) isPointsListed(id int64) bool {
	return m.points.get(id) != nil ||
		slices.ContainsFunc(m.Settings.PointsChannels, func(c settings.PointsChannelOptions) bool { return c.ID == id })
}

// idlePointsSlots is the number of points slots that neither a listed channel nor an outside stream uses.
func (m *Miner) idlePointsSlots() int {
	return max(0, maxPointsSlots-m.outside.pointsCount()-len(m.chooseListedPoints()))
}

// keepIdlePoints forgets the channels that have no points slot.
func (m *Miner) keepIdlePoints() {
	m.idlePoints.channels = slices.DeleteFunc(m.idlePoints.channels, func(c *idlePointsChannel) bool {
		if slices.ContainsFunc(m.pointsSlots, func(w Watched) bool { return w.Channel == c.channel }) {
			return false
		}
		c.channel.Remove()
		return true
	})
}

// checkIdlePoints fills the free points slots once outside streams had time to be noticed. Followed channels that went
// live take the slots of recommended ones.
func (m *Miner) checkIdlePoints(ctx context.Context) error {
	s := &m.idlePoints
	if m.Settings.Paused || m.lastUpdated.IsZero() {
		s.waitingSince = time.Time{}
		return nil
	}
	now := time.Now()
	if s.waitingSince.IsZero() {
		s.waitingSince = now
	}
	if !m.Settings.IdlePoints || now.Sub(s.waitingSince) < idleDelay {
		return nil
	}
	m.skipStalledPoints(now)
	slots := m.idlePointsSlots()
	followed := 0
	for _, c := range s.channels {
		if c.followed {
			followed++
		}
	}
	empty := max(0, slots-len(s.channels))
	freed := empty > s.empty
	s.empty = min(s.empty, empty)
	if followed >= slots || !freed && now.Before(s.nextSearch) {
		return nil
	}
	s.nextSearch = now.Add(idleSearchInterval)
	found, err := m.findIdlePoints(ctx, slots-followed, empty)
	if canceled(ctx) {
		return ctx.Err()
	}
	s.empty = max(0, empty-len(found))
	if err != nil {
		s.nextSearch = time.Now().Add(idleRetryInterval)
	}
	// Mining may have been paused or the setting turned off during the search.
	if m.Settings.Paused || !m.Settings.IdlePoints {
		return err
	}
	if len(found) > 0 {
		s.message = ""
		s.channels = append(s.channels, found...)
		slices.SortStableFunc(s.channels, func(a, b *idlePointsChannel) int { return compareDesc(a.followed, b.followed) })
		m.requestSwitch()
	} else if err == nil && len(s.channels) == 0 {
		m.printIdlePointsResult(fmt.Sprintf("No followed or recommended channel to earn points on was found, searching again every %.0f minutes", idleSearchInterval.Minutes()))
	}
	return err
}

// printIdlePointsResult prints why no channel was found, but not again after each search.
func (m *Miner) printIdlePointsResult(message string) {
	if message != m.idlePoints.message {
		m.Print(message)
	}
	m.idlePoints.message = message
}

// skipStalledPoints gives up channels that earn nothing.
func (m *Miner) skipStalledPoints(now time.Time) {
	stalled := false
	for _, c := range m.idlePoints.channels {
		if balance := m.points.balances[c.channel.ID]; balance != c.balance {
			c.balance, c.progressAt = balance, now
		}
		if now.Sub(c.progressAt) >= idlePointsStall {
			m.printf("No channel points on %s, looking for another channel", c.channel.Name())
			m.idlePoints.skipped[c.channel.ID] = now.Add(stallSkip)
			stalled = true
		}
	}
	if !stalled {
		return
	}
	lost := func(id int64) bool { return m.idlePoints.skipped[id].After(now) }
	m.pointsSlots = withoutSlots(m.pointsSlots, func(w Watched) bool {
		return m.idlePointsChannel(w.Channel.ID) == w.Channel && lost(w.Channel.ID)
	})
	m.keepIdlePoints()
	m.slotsRemoved()
	m.requestSwitch()
}

// findIdlePoints returns up to slots followed channels, and recommended ones if fewer than empty were found. With an
// error, it returns the channels found before it.
func (m *Miner) findIdlePoints(ctx context.Context, slots, empty int) ([]*idlePointsChannel, error) {
	src := m.idlePoints.source
	nav, err := src.sideNav(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[twitch.Int]bool{}
	followed := m.idlePointsCandidates(nav.liveFollowed(), seen)
	var recommended []model.UserData
	if empty > 0 {
		recommended = m.idlePointsCandidates(nav.recommended(), seen)
	}
	var logins []string
	for _, u := range slices.Concat(followed, recommended) {
		logins = append(logins, u.Login)
	}
	if len(logins) == 0 {
		return nil, nil
	}
	balances, err := src.balances(ctx, logins)
	if err != nil {
		return nil, err
	}
	var found []*idlePointsChannel
	var failed error
	pick := func(users []model.UserData, limit int, isFollowed bool) error {
		users = slices.DeleteFunc(users, func(u model.UserData) bool {
			_, ok := balances[int64(u.ID)]
			return !ok
		})
		slices.SortStableFunc(users, func(a, b model.UserData) int {
			return cmp.Compare(balances[int64(b.ID)], balances[int64(a.ID)])
		})
		for _, u := range users {
			if len(found) >= limit {
				return nil
			}
			ch, err := m.openIdlePoints(ctx, src, u)
			if err != nil {
				if !isGQLError(err) {
					return err
				}
				m.logf("Channel for idle points unavailable: %s: %v", u.Login, err)
				failed = cmp.Or(failed, err)
				continue
			}
			if ch == nil {
				continue
			}
			balance := balances[ch.ID]
			m.points.balances[ch.ID] = balance
			found = append(found, &idlePointsChannel{channel: ch, followed: isFollowed, balance: balance, progressAt: time.Now()})
		}
		return nil
	}
	if err := pick(followed, slots, true); err != nil {
		return found, err
	}
	if err := pick(recommended, empty, false); err != nil {
		return found, err
	}
	if len(found) >= empty {
		failed = nil
	}
	return found, failed
}

// idlePointsCandidates returns the channels that may fill a points slot and weren't seen yet.
func (m *Miner) idlePointsCandidates(streams []sideNavStream, seen map[twitch.Int]bool) []model.UserData {
	now := time.Now()
	var out []model.UserData
	for _, s := range streams {
		id := int64(s.user.ID)
		held := slices.ContainsFunc(m.idlePoints.channels, func(c *idlePointsChannel) bool { return c.channel.ID == id })
		if seen[s.user.ID] || held || m.isPointsListed(id) || m.outside.isWatched(id) || m.idlePoints.skipped[id].After(now) ||
			slices.ContainsFunc(m.Settings.Exclude, func(name string) bool { return strings.EqualFold(name, s.game) }) {
			continue
		}
		seen[s.user.ID] = true
		out = append(out, s.user)
	}
	return out
}

// openIdlePoints returns the live channel, or nil if it is offline or the account may not watch it.
func (m *Miner) openIdlePoints(ctx context.Context, src idlePointsSource, user model.UserData) (*model.Channel, error) {
	skip := func() { m.idlePoints.skipped[int64(user.ID)] = time.Now().Add(stallSkip) }
	token, err := src.playback(ctx, user.Login)
	if err != nil {
		return nil, err
	}
	if reason, forbidden := token.forbidden(); forbidden {
		m.logf("Skipping %s, which can't be watched: %s", user.Login, reason)
		skip()
		return nil, nil
	}
	ch := model.UserChannel(int64(user.ID), user.Login, user.DisplayName)
	stream, err := src.stream(ctx, ch)
	if err != nil {
		return nil, err
	}
	if stream == nil {
		skip()
		return nil, nil
	}
	ch.Stream = stream
	m.setAvatar(user.Login, user.ProfileImageURL)
	return ch, nil
}

// ApplyIdlePoints searches right away if idle points were turned on, or gives up their channels. Call it within Do.
func (m *Miner) ApplyIdlePoints() {
	m.idlePoints.message = ""
	m.idlePoints.nextSearch = time.Time{}
	if len(m.idlePoints.channels) > 0 {
		m.requestSwitch()
	}
	m.idle.wake.set()
}

// IdlePointsTimerRunning is true while the search for channels to fill the points slots waits for outside streams to be
// noticed. Call it within View.
func (m *Miner) IdlePointsTimerRunning() bool {
	since := m.idlePoints.waitingSince
	return m.Settings.IdlePoints && !m.Settings.Paused && !m.lastUpdated.IsZero() && m.idlePointsSlots() > 0 &&
		(since.IsZero() || time.Since(since) < idleDelay)
}
