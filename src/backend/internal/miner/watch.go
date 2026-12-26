package miner

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

const (
	minute     = time.Minute
	almostDone = 10 * time.Second
)

type progressTracker struct {
	drop         *model.Drop
	minuteEndsAt time.Time
}

func (p *progressTracker) minuteAlmostDone() bool {
	return p.minuteEndsAt.IsZero() || time.Until(p.minuteEndsAt) <= almostDone
}

func (p *progressTracker) display(drop *model.Drop, countdown bool) {
	p.stopTimer()
	p.drop = drop
	if drop != nil && countdown {
		if p.minuteEndsAt.After(time.Now()) {
			return
		}
		if drop.RemainingMinutes() > 0 {
			p.minuteEndsAt = time.Now().Add(minute)
		} else {
			p.minuteEndsAt = time.Time{}
		}
	}
}

func (p *progressTracker) stopTimer() { p.minuteEndsAt = time.Time{} }

func (m *Miner) displayDrop(drop *model.Drop, countdown bool) {
	if !m.Settings.Paused {
		m.progress.display(drop, countdown)
	}
}

func (m *Miner) displayFirstDrop(c *model.Campaign, countdown bool) {
	if c == nil {
		return
	}
	if d := c.FirstDrop(); d != nil {
		m.displayDrop(d, countdown)
	}
}

func (m *Miner) dropWatching() *model.Channel {
	if m.primaryReason == ReasonDrop {
		return m.watching
	}
	return nil
}

func (m *Miner) isWanted(g model.Game) bool { return gameIndex(m.wantedGames, &g) >= 0 }

func (m *Miner) updateWantedGames() {
	m.wantedGames = nil
	priority := m.Settings.Priority
	priorityOnly := m.Settings.PriorityMode == settings.PriorityOnly
	sorted := slices.Clone(m.inventory)
	switch m.Settings.PriorityMode {
	case settings.EndingSoonest:
		slices.SortStableFunc(sorted, func(a, b *model.Campaign) int { return a.EndsAt.Compare(b.EndsAt) })
	case settings.LowAvailabilityFirst:
		slices.SortStableFunc(sorted, func(a, b *model.Campaign) int { return cmp.Compare(a.Availability(), b.Availability()) })
	}
	rank := func(c *model.Campaign) int {
		if i := slices.Index(priority, c.Game.Name); i >= 0 {
			return i
		}
		return maxInt
	}
	slices.SortStableFunc(sorted, func(a, b *model.Campaign) int { return cmp.Compare(rank(a), rank(b)) })
	slices.SortStableFunc(sorted, func(a, b *model.Campaign) int { return compareDesc(a.IsChannelBadge, b.IsChannelBadge) })
	m.inventory = sorted
	for _, c := range m.inventory {
		g := c.Game
		if !m.isWanted(g) && !settings.Contains(m.Settings.Exclude, g.Name) &&
			(!priorityOnly || slices.Contains(priority, g.Name) || c.IsReward) && c.CanFinish() {
			m.wantedGames = append(m.wantedGames, g)
		}
	}
	if m.Settings.PinnedCampaign == "" {
		return
	}
	pinned := m.Pinned()
	if pinned != nil && pinned.CanFinish() {
		if i := gameIndex(m.wantedGames, &pinned.Game); i >= 0 {
			m.wantedGames = slices.Delete(m.wantedGames, i, i+1)
		}
		m.wantedGames = slices.Insert(m.wantedGames, 0, pinned.Game)
		return
	}
	if pinned != nil && pinned.WaitsForRepeat() {
		return
	}
	if pinned != nil {
		m.printf("Pinned campaign %s can't be mined any more, unpinning it", pinned.Name)
	} else {
		m.Print("Pinned campaign is no longer available, unpinning it")
	}
	m.Settings.PinnedCampaign = ""
	m.pinChanged()
}

// compareDesc orders true before false.
func compareDesc(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}

func (m *Miner) cleanupChannels(full bool) {
	var remove []*model.Channel
	for _, ch := range m.channelList {
		if len(m.wantedGames) == 0 || full ||
			(!ch.ACLBased && (ch.Offline() || ch.Game() == nil || !m.isWanted(*ch.Game()))) {
			remove = append(remove, ch)
		}
	}
	for _, ch := range remove {
		delete(m.channels, ch.ID)
		m.channelList = slices.DeleteFunc(m.channelList, func(c *model.Channel) bool { return c == ch })
		ch.Remove()
	}
}

func (m *Miner) requestRegather() {
	if m.state == Restart || m.state == Exit {
		return
	}
	if len(m.wantedGames) > 0 {
		m.changeState(ChannelsFetch)
	} else {
		m.changeState(ChannelSwitch)
	}
}

func (m *Miner) switchChannel() {
	selected := m.selected
	m.selected = nil
	if m.Settings.Paused {
		m.next(Idle)
		return
	}
	// A channel watched outside AutoLurk takes one of Twitch's two watch slots.
	slots := 2
	if m.outside.openCount() > 0 {
		slots = 1
	}
	var streaks, pointsChannels []*model.Channel
	for _, p := range m.points.streakCandidates() {
		if !m.outside.isWatched(p.Channel.ID) {
			streaks = append(streaks, p.Channel)
		}
	}
	for _, p := range m.points.pointsCandidates() {
		if !m.outside.isWatched(p.Channel.ID) {
			pointsChannels = append(pointsChannels, p.Channel)
		}
	}
	if len(streaks) > 0 && selected == nil {
		var second *model.Channel
		reason := ReasonNone
		switch {
		case slots < 2:
		case len(streaks) > 1:
			second, reason = streaks[1], ReasonStreak
		default:
			for _, c := range pointsChannels {
				if !c.Is(streaks[0]) {
					second, reason = c, ReasonPoints
					break
				}
			}
		}
		if second == nil {
			reason = ReasonNone
		}
		m.watch(streaks[0], ReasonStreak, second, reason)
		m.stateChange.reset()
		return
	}
	var drop *model.Channel
	if tracked := m.channelByID(selected); tracked != nil && m.canWatch(tracked) {
		drop = tracked
	} else {
		ordered := slices.Clone(m.channelList)
		slices.SortStableFunc(ordered, func(a, b *model.Channel) int { return cmp.Compare(m.priority(a), m.priority(b)) })
		for _, ch := range ordered {
			if m.shouldSwitch(ch) {
				drop = ch
				break
			}
		}
		if current := m.dropWatching(); drop == nil && current != nil && m.canWatch(current) {
			drop = current
		}
	}
	if drop != nil && selected == nil && !drop.Is(m.dropWatching()) && len(m.wantedGames) > 0 &&
		time.Since(m.channelsFetchedAt) > channelsMaxAge {
		// Channels other than the watched ones aren't tracked live, so look again before switching.
		m.next(ChannelsFetch)
		return
	}
	if drop != nil {
		m.watch(drop, ReasonDrop, nil, ReasonNone)
		m.stateChange.reset()
		return
	}
	points := pointsChannels[:min(slots, len(pointsChannels))]
	if len(points) > 0 {
		var second *model.Channel
		reason := ReasonNone
		if len(points) > 1 {
			second, reason = points[1], ReasonPoints
		}
		m.watch(points[0], ReasonPoints, second, reason)
		m.stateChange.reset()
		return
	}
	if m.watchIdleBadge() {
		m.stateChange.reset()
		return
	}
	if m.watching != nil {
		m.Print("No available channels to watch. Waiting for an ONLINE channel...")
	}
	if m.idleReason == "" {
		m.idleReason = "No live channel to watch"
	}
	m.next(Idle)
}

func (m *Miner) channelByID(ch *model.Channel) *model.Channel {
	if ch == nil {
		return nil
	}
	return m.channels[ch.ID]
}

func (m *Miner) priority(ch *model.Channel) int {
	if pinned := m.Pinned(); pinned != nil && pinned.CanEarn(ch, false) {
		return -1
	}
	best := maxInt
	if i := gameIndex(m.wantedGames, ch.Game()); i >= 0 {
		best = i
	}
	for _, c := range m.inventory {
		if c.IsChannelBadge && c.CanEarn(ch, false) {
			if i := gameIndex(m.wantedGames, &c.Game); i >= 0 && i < best {
				best = i
			}
		}
	}
	return best
}

func (m *Miner) canWatch(ch *model.Channel) bool {
	if m.Settings.Paused || !ch.Online() {
		return false
	}
	if until, ok := m.stalled[ch.ID]; ok && until.After(time.Now()) {
		return false
	}
	g := ch.Game()
	return slices.ContainsFunc(m.inventory, func(c *model.Campaign) bool {
		return c.CanEarn(ch, false) &&
			((g != nil && (ch.DropsEnabled() || c.IsReward) && m.isWanted(*g)) ||
				c.Game.IsSpecial() ||
				(c.IsChannelBadge && m.isWanted(c.Game)))
	})
}

func (m *Miner) shouldSwitch(ch *model.Channel) bool {
	if !m.canWatch(ch) {
		return false
	}
	watching := m.dropWatching()
	if watching == nil || !m.canWatch(watching) {
		return true
	}
	channelOrder, watchingOrder := m.priority(ch), m.priority(watching)
	return channelOrder < watchingOrder || (channelOrder == watchingOrder && ch.ACLBased && !watching.ACLBased)
}

func (m *Miner) watch(ch *model.Channel, reason WatchReason, second *model.Channel, secondReason WatchReason) {
	m.activity = ActivityActive
	m.idleReason = ""
	if reason != ReasonBadge {
		m.clearIdleBadge()
	}
	previous, previousSecond := m.watching, m.second
	if previous != nil {
		previous.IsWatching = false
	}
	if previousSecond != nil {
		previousSecond.IsWatching = false
	}
	for _, listed := range m.channelList {
		listed.IsWatching = listed.Is(ch) || listed.Is(second)
	}
	ch.IsWatching = true
	if second != nil {
		second.IsWatching = true
	}
	sameSecond := (second == nil && previousSecond == nil) || second.Is(previousSecond)
	changed := !ch.Is(previous) || reason != m.primaryReason || !sameSecond || secondReason != m.secondReason
	m.primaryReason = reason
	m.second = second
	m.secondReason = secondReason
	m.watching = ch
	m.watchingSet.set()
	if !ch.Is(previous) || reason != ReasonDrop {
		m.progressDropID = ""
		m.progressAt = time.Now()
		m.elsewhere = nil
	}
	if reason != ReasonDrop {
		m.setOutsideDrop(nil)
	}
	m.syncChannelTopics()
	if !ch.Is(previous) {
		if c := m.activeCampaign(ch); c != nil && c.FirstDrop() != nil {
			m.displayDrop(c.FirstDrop(), false)
		} else {
			m.progress.display(nil, true)
		}
	}
	if changed {
		parts := make([]string, 0, 2)
		for _, w := range m.Watched() {
			parts = append(parts, w.Channel.Name()+reasonText(w.Reason))
		}
		m.Print("Watching: " + strings.Join(parts, ", "))
	}
	switch {
	case m.watchedFor(ReasonDrop):
		m.status = "Mining drops"
	case m.watchedFor(ReasonStreak):
		m.status = "Keeping a watch streak"
	case m.watchedFor(ReasonBadge):
		m.status = "Earning a channel badge"
	default:
		m.status = "Earning channel points"
	}
}

func (m *Miner) watchedFor(reasons ...WatchReason) bool {
	for _, w := range m.Watched() {
		if slices.Contains(reasons, w.Reason) {
			return true
		}
	}
	return false
}

func reasonText(reason WatchReason) string {
	switch reason {
	case ReasonStreak:
		return " (watch streak)"
	case ReasonPoints:
		return " (channel points)"
	case ReasonBadge:
		return " (channel badge)"
	default:
		return ""
	}
}

func (m *Miner) stopWatching() {
	m.clearIdleBadge()
	m.progress.display(nil, true)
	m.watching = nil
	m.watchingSet.reset()
	m.second = nil
	m.primaryReason, m.secondReason = ReasonNone, ReasonNone
	for _, ch := range m.channelList {
		ch.IsWatching = false
	}
	for _, p := range m.points.channels {
		p.Channel.IsWatching = false
	}
	m.setOutsideDrop(nil)
	m.syncChannelTopics()
}

func (m *Miner) restartWatching() {
	m.progress.stopTimer()
	m.watchingRestart.set()
}

func (m *Miner) onDropClaimed(drop *model.Drop) {
	if m.reportedClaims[drop.ID] {
		return
	}
	m.reportedClaims[drop.ID] = true
	c := drop.Campaign
	m.printf("Claimed drop: %s %s (%d/%d)", c.Game.Name, drop.RewardsText(), c.ClaimedDrops(), c.TotalDrops())
	if m.hooks.DropClaimed != nil {
		m.hooks.DropClaimed(drop)
	}
}

func (m *Miner) watchLoop(ctx context.Context) error {
	for {
		if m.watching == nil {
			// Outside watching still has to expire while nothing is watched.
			if m.expireOutside() {
				m.requestSwitch()
			}
			if _, err := m.wait(ctx, &m.watchingSet, watchInterval); err != nil {
				return err
			}
			continue
		}
		ch := m.watching
		if !ch.Online() {
			wasDrop := m.primaryReason == ReasonDrop
			m.stopWatching()
			if wasDrop {
				m.requestRegather()
			} else {
				m.requestSwitch()
			}
			continue
		}
		reason := m.primaryReason
		started := time.Now()
		streakEnded := false
		targets := []*model.Channel{ch}
		if m.second != nil && m.second.Online() {
			targets = append(targets, m.second)
		}
		for _, target := range targets {
			m.outside.minerWatched(target.ID)
			ok, err := m.sendWatch(ctx, target)
			switch {
			case canceled(ctx):
				return ctx.Err()
			case err != nil:
				m.logf("Watch request failed for channel: %s\n%v", target.Name(), err)
			case ok:
				if m.points.addWatched(target.ID, watchInterval) {
					streakEnded = true
				}
			default:
				m.logf("Watch request failed for channel: %s", target.Name())
			}
		}
		if m.expireOutside() {
			streakEnded = true
		}
		if streakEnded {
			m.requestSwitch()
		}
		if m.watchedFor(ReasonStreak, ReasonPoints) && time.Since(m.lastPointsRefresh) >= pointsRefreshInterval {
			m.lastPointsRefresh = time.Now()
			if err := m.points.refresh(ctx); err != nil {
				if canceled(ctx) {
					return ctx.Err()
				}
				m.logf("Channel points refresh failed: %v", err)
			}
		}
		if reason == ReasonDrop && slices.ContainsFunc(m.inventory, func(c *model.Campaign) bool { return c.IsReward }) &&
			(ch.ID != m.lastRewardPollChan || time.Since(m.lastRewardPoll) >= rewardPollInterval) {
			changed, err := m.pollRewardProgress(ctx, ch)
			switch {
			case canceled(ctx):
				return ctx.Err()
			case err != nil:
				m.logf("Reward progress check failed for channel: %s\n%v", ch.Name(), err)
			case changed:
				m.changeState(GamesUpdate)
			}
		}
		if reason == ReasonBadge {
			if err := m.trackIdleBadge(ctx); err != nil {
				if canceled(ctx) {
					return ctx.Err()
				}
				m.logf("Badge progress check failed for channel: %s\n%v", ch.Name(), err)
			}
			if m.watching == nil {
				continue
			}
		}
		if err := m.sleep(ctx, remaining(15*time.Second, started)); err != nil {
			return err
		}
		if m.watching == ch && m.primaryReason != ReasonBadge && m.progress.minuteAlmostDone() {
			if err := m.estimateProgress(ctx, ch); err != nil {
				if canceled(ctx) {
					return ctx.Err()
				}
				m.logf("Progress check failed: %v", err)
			}
		}
		stalled := reason == ReasonDrop && m.dropWatching() == ch && m.isStalled(ch)
		if stalled && m.outside.openCount() > 0 {
			if !m.pausedOutside {
				m.printf("No drop progress on %s while a stream is open outside AutoLurk. Close it to continue.", ch.Name())
			}
			m.pausedOutside = true
		} else if stalled {
			m.pausedOutside = false
			m.printf("No drop progress on %s for %.0f minutes, looking for another channel", ch.Name(), m.Intervals.StallTimeout().Minutes())
			m.stalled[ch.ID] = time.Now().Add(stallSkip)
			m.stopWatching()
			m.requestRegather()
			continue
		}
		m.watchingRestart.reset()
		if _, err := m.wait(ctx, &m.watchingRestart, max(remaining(watchInterval, started), time.Nanosecond)); err != nil {
			return err
		}
	}
}

type dropSession struct {
	CurrentUser *struct {
		DropCurrentSession *struct {
			DropID                string          `json:"dropID"`
			CurrentMinutesWatched twitch.Int      `json:"currentMinutesWatched"`
			Channel               *model.UserData `json:"channel"`
		} `json:"dropCurrentSession"`
	} `json:"currentUser"`
}

func (m *Miner) estimateProgress(ctx context.Context, ch *model.Channel) error {
	data, err := m.gql1(ctx, twitch.DropSession.With(twitch.Vars{"channelID": idString(ch.ID)}))
	if err != nil && !isGQLError(err) {
		return err
	}
	session, _ := twitch.Decode[dropSession](data)
	var current *struct {
		DropID                string          `json:"dropID"`
		CurrentMinutesWatched twitch.Int      `json:"currentMinutesWatched"`
		Channel               *model.UserData `json:"channel"`
	}
	if session.CurrentUser != nil {
		current = session.CurrentUser.DropCurrentSession
	}
	if m.dropWatching() == ch {
		var credited *model.UserData
		minutes := 0
		if current != nil {
			credited, minutes = current.Channel, int(current.CurrentMinutesWatched)
		}
		if err := m.checkDropChannel(ctx, ch, credited, minutes); err != nil {
			return err
		}
	}
	if current != nil {
		if drop := m.drops[current.DropID]; drop != nil && drop.CanEarn(ch, false) {
			drop.UpdateMinutes(int(current.CurrentMinutesWatched))
			m.displayFirstDrop(drop.Campaign, true)
			m.noteProgress(drop)
			m.logf("Drop progress from GQL: %s (%s, %d/%d)", drop.Name, drop.Campaign.Game.Name, drop.CurrentMinutes(), drop.RequiredMinutes)
			return nil
		}
	}
	if active := m.activeCampaign(ch); active != nil {
		if active.BumpMinutes(ch) {
			m.logf("At least one of the drops in campaign \"%s (%s)\" has reached the maximum extra minutes limit!", active.Name, active.Game.Name)
			m.changeState(ChannelSwitch)
		}
		m.displayFirstDrop(active, true)
		if d := active.FirstDrop(); d != nil {
			m.logf("Drop progress from active search: %s", d)
		} else {
			m.logf("Drop progress from active search: %s", active.Game.Name)
		}
	} else {
		m.logf("No active drop could be determined")
	}
	return nil
}

func (m *Miner) noteProgress(drop *model.Drop) {
	if drop.ID == m.progressDropID && drop.CurrentMinutes() <= m.progressMinutes {
		return
	}
	m.progressDropID = drop.ID
	m.progressMinutes = drop.CurrentMinutes()
	m.progressAt = time.Now()
	m.pausedOutside = false
}

func (m *Miner) isStalled(ch *model.Channel) bool {
	if time.Since(m.progressAt) < m.Intervals.StallTimeout() {
		return false
	}
	c := m.activeCampaign(ch)
	return c != nil && !c.IsReward && c.FirstDrop() != nil
}

// checkDropChannel notices when the drop session names another channel. The session keeps naming
// the last credited channel for a while after a switch, so another channel only counts once its
// minutes go up.
func (m *Miner) checkDropChannel(ctx context.Context, watching *model.Channel, credited *model.UserData, minutes int) error {
	var id int64
	if credited != nil {
		id = int64(credited.ID)
	}
	previous := m.elsewhere
	if id == 0 || id == watching.ID {
		m.elsewhere = nil
		m.setOutsideDrop(nil)
		return nil
	}
	m.elsewhere = &elsewhere{channelID: id, minutes: minutes}
	if previous == nil || previous.channelID != id || minutes <= previous.minutes {
		return nil
	}
	w := &OutsideWatch{ChannelID: id, Login: credited.Name, Name: credited.DisplayName, Kind: OutsideDrop}
	if err := m.lookUpAvatar(ctx, w.Login); err != nil {
		return err
	}
	if m.setOutsideDrop(w) {
		m.printf("Drop progress is counted on %s instead of %s. Is %s open somewhere else?", w.Name, watching.Name(), w.Name)
	}
	return nil
}

// expireOutside forgets the channels no longer watched outside and reports whether there were any.
func (m *Miner) expireOutside() bool {
	expired := m.outside.expire()
	for _, w := range expired {
		m.printf("%s is no longer watched outside AutoLurk", w.Name)
	}
	if m.pausedOutside && m.outside.openCount() == 0 {
		// The channel gets a new chance to make progress.
		m.pausedOutside = false
		m.progressAt = time.Now()
	}
	return len(expired) > 0
}

func (m *Miner) setOutsideDrop(w *OutsideWatch) bool {
	return m.outside.setDrop(w)
}

func (m *Miner) onOutsidePoints(ctx context.Context, channelID int64, known *model.Channel) error {
	if m.outside.minerWatchedRecently(channelID) {
		return nil
	}
	var login, name string
	if known != nil {
		login, name = known.Login, known.Name()
	} else {
		users, err := m.anonGQL1(ctx, twitch.UsersByID.With(twitch.Vars{"ids": []string{idString(channelID)}}))
		if err != nil {
			if canceled(ctx) {
				return ctx.Err()
			}
			m.logf("Channel lookup failed: %v", err)
		} else if data, ok := twitch.Data[usersData](users); ok && len(data.Users) > 0 && data.Users[0] != nil {
			user := data.Users[0]
			login, name = user.Login, user.DisplayName
			m.setAvatar(login, user.ProfileImageURL)
		}
	}
	if login == "" {
		login = idString(channelID)
	}
	if name == "" {
		name = login
	}
	if !m.outside.isWatched(channelID) && login != idString(channelID) {
		if err := m.lookUpAvatar(ctx, login); err != nil {
			return err
		}
	}
	if !m.outside.addPoints(OutsideWatch{ChannelID: channelID, Login: login, Name: name, Kind: OutsidePoints}) {
		return nil
	}
	m.printf("%s is being watched outside AutoLurk", name)
	m.requestSwitch()
	return nil
}

func (m *Miner) activeCampaign(ch *model.Channel) *model.Campaign {
	if len(m.wantedGames) == 0 {
		return nil
	}
	watching := m.watching
	if watching == nil {
		watching = ch
	}
	if watching == nil {
		return nil
	}
	var best *model.Campaign
	for _, c := range m.inventory {
		if !c.CanEarn(watching, false) {
			continue
		}
		if best == nil || (c.IsPinned() && !best.IsPinned()) ||
			(c.IsPinned() == best.IsPinned() && c.RemainingMinutes() < best.RemainingMinutes()) {
			best = c
		}
	}
	return best
}
