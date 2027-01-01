package miner

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
)

const (
	StreakReason    = "WATCH_STREAK"
	ClaimReason     = "CLAIM"
	WatchReasonCode = "WATCH"
	RaidReason      = "RAID"
)

// PointsEarned is channel points earned on a listed channel or one watched for points while idle.
type PointsEarned struct {
	ChannelID int64
	Login     string
	Name      string
	Points    int
	Reason    string
}

type StreakState string

const (
	StreakUnknown  StreakState = "unknown"
	StreakPending  StreakState = "pending"
	StreakEarned   StreakState = "earned"
	StreakMissed   StreakState = "missed"
	StreakNotGiven StreakState = "notGiven"
	StreakDisabled StreakState = "disabled"
)

const (
	// A stream that comes back this soon after going offline continues the same streak.
	streakRestartGap = 30 * time.Minute
	// Twitch gives the streak within 10 minutes; without the streak query, a streak kept elsewhere would never end.
	streakWatchLimit        = 15 * time.Minute
	checkedStreakWatchLimit = 30 * time.Minute
)

// PointsChannel is a channel of the channel points list with its watch streak.
type PointsChannel struct {
	Channel         *model.Channel
	Streak          StreakState
	StreakCount     *int
	StreaksDisabled bool
	streakBroadcast int64
	streakWatched   time.Duration
	offlineAt       time.Time
}

func newPointsChannel(ch *model.Channel) *PointsChannel {
	return &PointsChannel{Channel: ch, Streak: StreakUnknown}
}

func (p *PointsChannel) streakPending() bool { return p.Channel.Online() && p.Streak == StreakPending }

func (p *PointsChannel) updateStreak() {
	if p.StreaksDisabled {
		p.Streak = StreakDisabled
		return
	}
	if p.Channel.Stream == nil {
		if p.offlineAt.IsZero() {
			p.offlineAt = time.Now()
		}
		if p.Streak == StreakPending && p.streakBroadcast != 0 {
			p.Streak = StreakMissed
		}
		return
	}
	broadcast := p.Channel.Stream.BroadcastID
	resumed := !p.offlineAt.IsZero() && time.Since(p.offlineAt) < streakRestartGap
	p.offlineAt = time.Time{}
	if broadcast == p.streakBroadcast {
		if p.Streak == StreakMissed || p.Streak == StreakUnknown {
			p.Streak = StreakPending
		}
		return
	}
	p.streakBroadcast = broadcast
	if resumed && (p.Streak == StreakEarned || p.Streak == StreakNotGiven) {
		return
	}
	p.streakWatched = 0
	p.Streak = StreakPending
}

func (p *PointsChannel) setStreaksDisabled(disabled bool) {
	p.StreaksDisabled = disabled
	if disabled {
		p.Streak = StreakDisabled
	} else if p.Streak == StreakDisabled {
		p.Streak = StreakUnknown
	}
	p.updateStreak()
}

// applyStreak sets the streak Twitch reports. earnedThisStream is true if its last increase was during the current stream.
func (p *PointsChannel) applyStreak(count int, earnedThisStream bool) {
	p.StreakCount = &count
	if earnedThisStream && (p.Streak == StreakPending || p.Streak == StreakNotGiven || p.Streak == StreakUnknown) {
		p.Streak = StreakEarned
	}
}

// addWatched returns true if the streak was given up on.
func (p *PointsChannel) addWatched(watched time.Duration) bool {
	if !p.streakPending() {
		return false
	}
	p.streakWatched += watched
	limit := checkedStreakWatchLimit
	if p.StreakCount == nil {
		limit = streakWatchLimit
	}
	if p.streakWatched < limit {
		return false
	}
	p.Streak = StreakNotGiven
	return true
}

func (p *PointsChannel) onStreakEarned() {
	if p.Streak == StreakPending && p.StreakCount != nil {
		count := *p.StreakCount + 1
		p.StreakCount = &count
	}
	p.Streak = StreakEarned
}

type channelPoints struct {
	m        *Miner
	balances map[int64]int
	claims   map[int64]*model.Channel
	raidIDs  map[int64]string
	raids    map[int64]*model.Channel
	channels []*PointsChannel
	unknown  map[int64]bool
	checked  map[int64]bool
	// kept holds the broadcast whose watch streak was last reported, per channel.
	kept map[int64]int64
}

func newChannelPoints(m *Miner) *channelPoints {
	return &channelPoints{
		m:        m,
		balances: map[int64]int{},
		claims:   map[int64]*model.Channel{},
		raidIDs:  map[int64]string{},
		raids:    map[int64]*model.Channel{},
		unknown:  map[int64]bool{},
		checked:  map[int64]bool{},
		kept:     map[int64]int64{},
	}
}

func (cp *channelPoints) get(id int64) *PointsChannel {
	for _, p := range cp.channels {
		if p.Channel.ID == id {
			return p
		}
	}
	return nil
}

// earning returns the channel if it is listed or watched for points while idle.
func (cp *channelPoints) earning(id int64) *model.Channel {
	if p := cp.get(id); p != nil {
		return p.Channel
	}
	return cp.m.idlePointsChannel(id)
}

func (cp *channelPoints) owner(ch *model.Channel) *PointsChannel {
	for _, p := range cp.channels {
		if p.Channel == ch {
			return p
		}
	}
	return nil
}

func (cp *channelPoints) streakCandidates() []*PointsChannel {
	var out []*PointsChannel
	for _, p := range cp.channels {
		if p.streakPending() && cp.m.Settings.PointsOptions(p.Channel.ID).Streak {
			out = append(out, p)
		}
	}
	return out
}

func (cp *channelPoints) pointsCandidates() []*PointsChannel {
	var out []*PointsChannel
	for _, p := range cp.channels {
		if p.Channel.Online() && cp.m.Settings.PointsOptions(p.Channel.ID).Points {
			out = append(out, p)
		}
	}
	return out
}

// load looks up the listed channels.
func (cp *channelPoints) load(ctx context.Context) error {
	m := cp.m
	entries := slices.Clone(m.Settings.PointsChannels)
	if len(entries) == 0 {
		for _, p := range cp.channels {
			p.Channel.Remove()
		}
		cp.channels = nil
		cp.unknown = map[int64]bool{}
		cp.checked = map[int64]bool{}
		return nil
	}
	ids := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	found, err := m.lookUpUsers(ctx, ids)
	if err != nil {
		return err
	}
	users := map[int64]model.UserData{}
	for _, u := range found {
		if _, ok := users[int64(u.ID)]; !ok {
			users[int64(u.ID)] = u
		}
	}
	cp.unknown = map[int64]bool{}
	cp.checked = map[int64]bool{}
	for _, id := range ids {
		cp.checked[id] = true
		if _, ok := users[id]; !ok {
			cp.unknown[id] = true
		}
	}
	var channels []*PointsChannel
	changed := false
	for i := range m.Settings.PointsChannels {
		entry := &m.Settings.PointsChannels[i]
		user, ok := users[entry.ID]
		if !ok {
			continue
		}
		if m.updateEntry(&entry.ChannelEntry, user) {
			changed = true
		}
		// A renamed channel gets a new Channel, which uses the login for streams.
		if known := cp.get(entry.ID); known != nil && known.Channel.Login == entry.Login {
			channels = append(channels, known)
		} else {
			channels = append(channels, newPointsChannel(model.UserChannel(entry.ID, entry.Login, entry.Name)))
		}
	}
	if changed {
		m.channelsChanged()
	}
	for _, p := range cp.channels {
		if !slices.Contains(channels, p) {
			p.Channel.Remove()
		}
	}
	cp.channels = channels
	if err := cp.loadStreakSettings(ctx); err != nil {
		return err
	}
	_, err = cp.poll(ctx)
	return err
}

func (cp *channelPoints) reorder() {
	order := cp.m.Settings.PointsChannels
	index := func(p *PointsChannel) int {
		for i, c := range order {
			if c.ID == p.Channel.ID {
				return i
			}
		}
		return maxInt
	}
	slices.SortStableFunc(cp.channels, func(a, b *PointsChannel) int { return index(a) - index(b) })
}

// poll checks which channels are live and returns true if one went online or offline.
func (cp *channelPoints) poll(ctx context.Context) (bool, error) {
	m := cp.m
	if len(cp.channels) == 0 {
		return false, nil
	}
	channels := make([]*model.Channel, len(cp.channels))
	ops := make([]twitch.Op, len(cp.channels))
	for i, p := range cp.channels {
		channels[i], ops[i] = p.Channel, streamOp(p.Channel)
	}
	responses, err := m.anonGQL(ctx, ops...)
	if err != nil {
		return false, err
	}
	users := streamUsers(channels, responses)
	changed := false
	for _, p := range slices.Clone(cp.channels) {
		user, ok := users[p.Channel.ID]
		if !ok {
			continue
		}
		wasOnline := p.Channel.Online()
		m.applyStatus(p.Channel, user, nil)
		p.updateStreak()
		if wasOnline != p.Channel.Online() {
			changed = true
		}
		if !wasOnline && p.Channel.Online() {
			m.checkPointsBadge(p.Channel)
		}
	}
	if err := cp.refresh(ctx); err != nil {
		if canceled(ctx) {
			return false, ctx.Err()
		}
		m.logf("Channel points refresh failed: %v", err)
	}
	return changed, nil
}

func (cp *channelPoints) refresh(ctx context.Context) error {
	if err := cp.loadContext(ctx); err != nil {
		return err
	}
	return cp.refreshStreaks(ctx)
}

type streakSettingsData struct {
	Settings *struct {
		ID                  twitch.Int `json:"id"`
		IsWatchStreakOptOut bool       `json:"isWatchStreakOptOut"`
	} `json:"channelViewerMilestoneSettings"`
}

func (cp *channelPoints) loadStreakSettings(ctx context.Context) error {
	ops := make([]twitch.Op, len(cp.channels))
	for i, p := range cp.channels {
		ops[i] = twitch.WatchStreakSettings.With(twitch.Vars{"channelID": idString(p.Channel.ID)})
	}
	responses, err := cp.m.anonGQL(ctx, ops...)
	if err != nil {
		if isGQLError(err) {
			cp.m.logf("Watch streak settings unavailable: %v", err)
			return nil
		}
		return err
	}
	for _, r := range responses {
		data, ok := twitch.Data[streakSettingsData](r)
		if !ok || data.Settings == nil {
			continue
		}
		if p := cp.get(int64(data.Settings.ID)); p != nil {
			p.setStreaksDisabled(data.Settings.IsWatchStreakOptOut)
		}
	}
	return nil
}

type watchStreaksData struct {
	Streaks []struct {
		Channel *struct {
			ID twitch.Int `json:"id"`
		} `json:"channel"`
		Value      twitch.Int `json:"value"`
		AchievedAt *string    `json:"achievedAt"`
	} `json:"batchGetWatchStreaks"`
}

func (cp *channelPoints) refreshStreaks(ctx context.Context) error {
	m := cp.m
	if len(cp.channels) == 0 {
		return nil
	}
	data, err := m.gql1(ctx, twitch.WatchStreaks)
	if err != nil {
		if isGQLError(err) {
			m.logf("Watch streaks unavailable: %v", err)
			return nil
		}
		return err
	}
	starts, err := cp.streamStarts(ctx)
	if err != nil {
		return err
	}
	response, _ := twitch.Decode[watchStreaksData](data)
	type streak struct {
		value      int
		achievedAt *string
	}
	streaks := map[int64]streak{}
	for _, s := range response.Streaks {
		if s.Channel != nil {
			streaks[int64(s.Channel.ID)] = streak{int(s.Value), s.AchievedAt}
		}
	}
	changed := false
	for _, p := range cp.channels {
		before := p.Streak
		if s, ok := streaks[p.Channel.ID]; ok {
			start, live := starts[p.Channel.ID]
			earned, report := streakAchieved(s.achievedAt, live, start, m.startedAt)
			p.applyStreak(s.value, earned)
			if report {
				cp.onStreakTransition(p, before)
			}
		} else {
			p.applyStreak(0, false)
		}
		if before != p.Streak {
			changed = true
		}
	}
	if changed {
		m.requestSwitch()
	}
	return nil
}

// streakAchieved reports whether the streak was kept during the current stream, and whether it was kept
// after the miner started, as one kept before was already counted.
func streakAchieved(achievedAt *string, live bool, streamStart, minerStart time.Time) (earned, report bool) {
	if !live || achievedAt == nil {
		return false, false
	}
	at, err := time.Parse(time.RFC3339, *achievedAt)
	if err != nil || at.Before(streamStart) {
		return false, false
	}
	return true, !at.Before(minerStart)
}

func (cp *channelPoints) onStreakTransition(p *PointsChannel, before StreakState) {
	if before != StreakPending || p.Streak != StreakEarned {
		return
	}
	if p.Channel.Stream != nil {
		broadcast := p.Channel.Stream.BroadcastID
		if broadcast != 0 && cp.kept[p.Channel.ID] == broadcast {
			return
		}
		cp.kept[p.Channel.ID] = broadcast
	}
	count := ""
	if p.StreakCount != nil {
		count = fmt.Sprintf(" (%d in a row)", *p.StreakCount)
	}
	cp.m.printf("Watch streak kept on %s%s", p.Channel.Name(), count)
	if cp.m.hooks.StreakKept != nil {
		cp.m.hooks.StreakKept(p.Channel)
	}
}

type streamStartsData struct {
	Users []*struct {
		ID     twitch.Int `json:"id"`
		Stream *struct {
			CreatedAt string `json:"createdAt"`
		} `json:"stream"`
	} `json:"users"`
}

func (cp *channelPoints) streamStarts(ctx context.Context) (map[int64]time.Time, error) {
	var live []string
	for _, p := range cp.channels {
		if p.Channel.Online() {
			live = append(live, idString(p.Channel.ID))
		}
	}
	out := map[int64]time.Time{}
	if len(live) == 0 {
		return out, nil
	}
	r, err := cp.m.anonGQL1(ctx, twitch.StreamStarts.With(twitch.Vars{"ids": live}))
	if err != nil {
		return nil, err
	}
	data, _ := twitch.Data[streamStartsData](r)
	for _, u := range data.Users {
		if u == nil || u.Stream == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, u.Stream.CreatedAt)
		if err != nil {
			return nil, err
		}
		out[int64(u.ID)] = at
	}
	return out, nil
}

type pointsContextData struct {
	Community *struct {
		Channel *struct {
			ID       twitch.Int `json:"id"`
			Settings *struct {
				IsEnabled bool `json:"isEnabled"`
			} `json:"communityPointsSettings"`
			Self *struct {
				CommunityPoints *struct {
					Balance        twitch.Int `json:"balance"`
					AvailableClaim *struct {
						ID string `json:"id"`
					} `json:"availableClaim"`
				} `json:"communityPoints"`
			} `json:"self"`
		} `json:"channel"`
	} `json:"community"`
}

// enabledBalance returns false if the channel has no channel points.
func (d pointsContextData) enabledBalance() (channelID int64, balance int, ok bool) {
	if d.Community == nil || d.Community.Channel == nil {
		return 0, 0, false
	}
	ch := d.Community.Channel
	if ch.Settings == nil || !ch.Settings.IsEnabled || ch.Self == nil || ch.Self.CommunityPoints == nil {
		return 0, 0, false
	}
	return int64(ch.ID), int(ch.Self.CommunityPoints.Balance), true
}

func (cp *channelPoints) loadContext(ctx context.Context) error {
	m := cp.m
	// Claims only appear while a channel is live, so offline channels are only loaded once for their balance.
	var ops []twitch.Op
	for _, p := range cp.channels {
		if _, known := cp.balances[p.Channel.ID]; p.Channel.Online() || !known {
			ops = append(ops, twitch.ChannelPointsContext.With(twitch.Vars{"channelLogin": p.Channel.Login}))
		}
	}
	for _, c := range m.idlePoints.channels {
		ops = append(ops, twitch.ChannelPointsContext.With(twitch.Vars{"channelLogin": c.channel.Login}))
	}
	if len(ops) == 0 {
		return nil
	}
	parts := chunks(ops, 20)
	results := make([][]jsontext.Value, len(parts))
	tw := m.tw
	err := m.unlocked(ctx, func() error {
		return fanOut(ctx, len(parts), func(ctx context.Context, i int) (err error) {
			results[i], err = tw.GQL(ctx, parts[i]...)
			return err
		})
	})
	if err != nil {
		if isGQLError(err) {
			m.logf("Channel points unavailable: %v", err)
			return nil
		}
		return err
	}
	for _, part := range results {
		for _, data := range part {
			r, _ := twitch.Decode[pointsContextData](data)
			if r.Community == nil || r.Community.Channel == nil {
				continue
			}
			ch := r.Community.Channel
			known := cp.earning(int64(ch.ID))
			if known == nil || ch.Self == nil || ch.Self.CommunityPoints == nil {
				continue
			}
			context := ch.Self.CommunityPoints
			cp.balances[known.ID] = int(context.Balance)
			if context.AvailableClaim != nil {
				if err := cp.claim(ctx, known.ID, context.AvailableClaim.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (cp *channelPoints) claim(ctx context.Context, channelID int64, claimID string) error {
	m := cp.m
	ch := cp.earning(channelID)
	if claimID == "" || ch == nil || !m.Settings.PointsOptions(channelID).Points {
		return nil
	}
	_, err := m.gql1(ctx, twitch.ClaimCommunityPoints.With(twitch.Vars{
		"input": twitch.Vars{"channelID": idString(channelID), "claimID": claimID},
	}))
	if err != nil {
		if isGQLError(err) {
			m.logf("Bonus claim failed: %v", err)
			return nil
		}
		return err
	}
	cp.claims[channelID] = ch
	return nil
}

type raidMessage struct {
	Type string `json:"type"`
	Raid *struct {
		ID                string  `json:"id"`
		TargetDisplayName *string `json:"target_display_name"`
		TargetLogin       string  `json:"target_login"`
	} `json:"raid"`
}

func (cp *channelPoints) joinRaid(ctx context.Context, channelID int64, message jsontext.Value) error {
	m := cp.m
	msg, ok := decode[raidMessage](message)
	if !ok || msg.Type != "raid_update_v2" || msg.Raid == nil {
		return nil
	}
	raidID := msg.Raid.ID
	ch := cp.earning(channelID)
	if raidID == "" || ch == nil || !m.Settings.PointsOptions(channelID).Points || cp.raidIDs[channelID] == raidID {
		return nil
	}
	cp.raidIDs[channelID] = raidID
	if _, err := m.gql1(ctx, twitch.JoinRaid.With(twitch.Vars{"input": twitch.Vars{"raidID": raidID}})); err != nil {
		if isGQLError(err) {
			m.logf("Raid join failed: %v", err)
			return nil
		}
		return err
	}
	cp.raids[channelID] = ch
	target := msg.Raid.TargetLogin
	if msg.Raid.TargetDisplayName != nil {
		target = *msg.Raid.TargetDisplayName
	}
	m.printf("Joining raid from %s to %s", ch.Name(), target)
	return nil
}

type pointsMessage struct {
	Type string `json:"type"`
	Data *struct {
		ChannelID twitch.Int `json:"channel_id"`
		PointGain *struct {
			ReasonCode  string     `json:"reason_code"`
			TotalPoints twitch.Int `json:"total_points"`
		} `json:"point_gain"`
		Balance *struct {
			Balance twitch.Int `json:"balance"`
		} `json:"balance"`
		Claim *struct {
			ID        string     `json:"id"`
			ChannelID twitch.Int `json:"channel_id"`
		} `json:"claim"`
	} `json:"data"`
}

func (cp *channelPoints) process(ctx context.Context, message jsontext.Value, watched func(int64) *model.Channel) error {
	m := cp.m
	msg, ok := decode[pointsMessage](message)
	if !ok || msg.Data == nil {
		return nil
	}
	data := msg.Data
	switch msg.Type {
	case "points-earned":
		channelID := int64(data.ChannelID)
		reason, amount := "", 0
		if data.PointGain != nil {
			reason, amount = data.PointGain.ReasonCode, int(data.PointGain.TotalPoints)
		}
		if data.Balance != nil {
			cp.balances[channelID] = int(data.Balance.Balance)
		}
		p := cp.get(channelID)
		if reason == StreakReason && p != nil {
			before := p.Streak
			p.onStreakEarned()
			cp.onStreakTransition(p, before)
			m.requestSwitch()
		}
		var bonus *model.Channel
		switch reason {
		case ClaimReason:
			bonus = cp.claims[channelID]
			delete(cp.claims, channelID)
		case RaidReason:
			bonus = cp.raids[channelID]
			delete(cp.raids, channelID)
		}
		watchedChannel := watched(channelID)
		if watchedChannel == nil && reason == WatchReasonCode {
			var known *model.Channel
			if p != nil {
				known = p.Channel
			}
			if err := m.onOutsidePoints(ctx, channelID, known); err != nil {
				return err
			}
		}
		earnedHere := watchedChannel != nil || bonus != nil || (reason == StreakReason && p != nil && !m.outside.takesPoints(channelID))
		ch := watchedChannel
		if ch == nil && p != nil {
			ch = p.Channel
		}
		if ch == nil {
			ch = bonus
		}
		if !earnedHere || ch == nil {
			return nil
		}
		m.logf("+%d channel points on %s: %s", amount, ch.Name(), reason)
		switch reason {
		case StreakReason:
			m.printf("Watch streak bonus on %s: +%d channel points", ch.Name(), amount)
		case ClaimReason:
			m.printf("Bonus claimed on %s: +%d channel points", ch.Name(), amount)
		case RaidReason:
			m.printf("Raid bonus on %s: +%d channel points", ch.Name(), amount)
		}
		if (cp.earning(channelID) != nil || bonus != nil) && m.hooks.PointsEarned != nil {
			m.hooks.PointsEarned(PointsEarned{ChannelID: channelID, Login: ch.Login, Name: ch.Name(), Points: amount, Reason: reason})
		}
	case "claim-available":
		if data.Claim == nil {
			return nil
		}
		return cp.claim(ctx, int64(data.Claim.ChannelID), data.Claim.ID)
	}
	return nil
}

// addWatched returns true if a streak was given up on.
func (cp *channelPoints) addWatched(channelID int64, watched time.Duration) bool {
	p := cp.get(channelID)
	if p == nil || !p.addWatched(watched) {
		return false
	}
	cp.m.printf("No watch streak on %s for this stream", p.Channel.Name())
	return true
}

// Channel points accessors; call them within View.

// PointsChannels are the listed channels that Twitch knows, in list order.
func (m *Miner) PointsChannels() []*PointsChannel { return m.points.channels }

func (m *Miner) PointsChannel(id int64) *PointsChannel { return m.points.get(id) }

func (m *Miner) Balance(id int64) (int, bool) {
	b, ok := m.points.balances[id]
	return b, ok
}

func (m *Miner) UnknownPointsChannels() map[int64]bool { return m.points.unknown }
