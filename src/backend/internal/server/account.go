package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/alerts"
	"github.com/rakijah/autolurk/internal/miner"
	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/store"
)

const (
	maxLogEntries     = 500
	maxHistoryEntries = 500
	minRestartDelay   = time.Minute
	maxRestartDelay   = 15 * time.Minute
	alertInterval     = 30 * time.Second
	applyDelay        = time.Second
	shutdownTimeout   = 8 * time.Second
	statusMaxAge      = 10 * time.Second
	staleAfter        = 2 * time.Hour
)

type accountPaths struct{ dir string }

func (p accountPaths) settings() string      { return filepath.Join(p.dir, "settings.json") }
func (p accountPaths) session() string       { return filepath.Join(p.dir, "session.json") }
func (p accountPaths) history() string       { return filepath.Join(p.dir, "history.json") }
func (p accountPaths) points() string        { return filepath.Join(p.dir, "points.json") }
func (p accountPaths) notifications() string { return filepath.Join(p.dir, "notifications.json") }
func (p accountPaths) log() string           { return filepath.Join(p.dir, "log.jsonl") }

// Account mines for one Twitch account, with its own settings and files. Its state is guarded by the
// miner lock: the miner calls its hooks with the lock held, and everything else uses View or Do.
type Account struct {
	ID     string
	paths  accountPaths
	miner  *miner.Miner
	alerts *alerts.Alerts
	log    *slog.Logger

	logFile       *logFile
	entries       []logEntry
	history       []claimedDrop
	earned        []*earnedPoints
	username      string
	avatarURL     string
	runningSince  time.Time
	loggedInSince time.Time
	loggedIn      bool
	err           string
	stopped       bool
	applyTimer    *time.Timer
	inventoryRev  int
	historyRev    int
	logRev        int
	pointsRev     int
	status        *statusDTO
	statusWork    int64
	statusBuiltAt time.Time

	onUsername func(string)
	onAvatar   func(string)
}

// unreadable reports whether a file couldn't be read, so saving would replace it without a backup.
func unreadable(err error) bool { return err != nil && !errors.Is(err, store.ErrInvalid) }

func newAccount(id, dir string, cache *miner.CampaignCache, label func() string, log *slog.Logger) (*Account, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	paths := accountPaths{dir}
	log = log.With("account", id)
	s, err := settings.Load(paths.settings())
	if unreadable(err) {
		return nil, fmt.Errorf("loading the settings: %w", err)
	}
	if err != nil {
		log.Warn("Loading the settings failed", "error", err)
	}
	notifications, err := alerts.New(paths.notifications(), label, log)
	if unreadable(err) {
		return nil, fmt.Errorf("loading the notification settings: %w", err)
	}
	if err != nil {
		log.Warn("Loading the notification settings failed", "error", err)
	}
	a := &Account{
		ID:            id,
		paths:         paths,
		miner:         miner.New(s, paths.session(), cache, log),
		alerts:        notifications,
		log:           log,
		logFile:       &logFile{path: paths.log(), max: maxLogEntries},
		runningSince:  time.Now(),
		loggedInSince: time.Now(),
	}
	if a.entries, err = a.logFile.load(); err != nil {
		log.Warn("Loading the log failed", "error", err)
	}
	if a.history, err = store.LoadJSON(paths.history(), func() []claimedDrop { return nil }); unreadable(err) {
		return nil, fmt.Errorf("loading the history: %w", err)
	} else if err != nil {
		log.Warn("Loading the history failed", "error", err)
	}
	if a.earned, err = store.LoadJSON(paths.points(), func() []*earnedPoints { return nil }); unreadable(err) {
		return nil, fmt.Errorf("loading the earned points: %w", err)
	} else if err != nil {
		log.Warn("Loading the earned points failed", "error", err)
	}
	a.miner.SetHooks(miner.Hooks{
		Output:           a.addLog,
		InventoryChanged: func() { a.inventoryRev++ },
		PinChanged: func() {
			a.inventoryRev++
			a.saveSettings()
		},
		DropClaimed:  a.onDropClaimed,
		PointsEarned: a.onPointsEarned,
		StreakKept:   a.onStreakKept,
		OwnAvatarChanged: func(url string) {
			a.avatarURL = url
			if a.onAvatar != nil {
				a.onAvatar(url)
			}
		},
		ChannelsChanged: func() {
			a.inventoryRev++
			a.saveSettings()
		},
		LoginChanged: a.onLoginChanged,
	})
	return a, nil
}

func (a *Account) onLoginChanged() {
	state := a.miner.Login.State()
	if state.LoggedIn() == a.loggedIn {
		return
	}
	a.loggedIn = state.LoggedIn()
	if !a.loggedIn {
		return
	}
	a.loggedInSince = time.Now()
	a.alerts.SetHadLogin(true)
	if state.Username != "" && state.Username != a.username {
		a.username = state.Username
		if a.onUsername != nil {
			a.onUsername(state.Username)
		}
	}
}

// Run mines and sends alerts until ctx ends.
func (a *Account) Run(ctx context.Context) {
	mining := make(chan struct{})
	go func() {
		defer close(mining)
		a.mine(ctx)
	}()
	ticker := time.NewTicker(alertInterval)
	defer ticker.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-ticker.C:
			var conditions []alerts.Condition
			a.miner.Do(func() { conditions = a.alertConditions() })
			a.alerts.Process(ctx, conditions)
		}
	}
	select {
	case <-mining:
	case <-time.After(shutdownTimeout):
	}
}

func (a *Account) mine(ctx context.Context) {
	delay := minRestartDelay
	for ctx.Err() == nil {
		started := time.Now()
		a.miner.Do(func() {
			a.runningSince = started
			a.stopped = false
		})
		err := a.miner.Run(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		a.log.Error("Mining stopped", "error", err)
		a.miner.Do(func() {
			if a.miner.LastUpdated().After(started) {
				delay = minRestartDelay
			}
			a.err = err.Error()
			a.stopped = true
			a.runningSince = time.Now()
			a.addLog(fmt.Sprintf("Mining stopped, restarting in %.0f minutes: %v", delay.Minutes(), err))
		})
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		delay = min(delay*2, maxRestartDelay)
	}
}

func (a *Account) clearResolvedError() {
	if !a.stopped && a.miner.LastUpdated().After(a.runningSince) {
		a.err = ""
	}
}

func (a *Account) alertConditions() []alerts.Condition {
	a.clearResolvedError()
	m := a.miner
	var out []alerts.Condition
	if m.Login.State().Pending() && a.alerts.HadLogin() {
		out = append(out, alerts.Condition{Key: "login", Type: alerts.Login, Alert: alerts.Alert{
			Title: "Twitch login needed", Message: "Mining is paused until you log in again.", Urgent: true,
		}})
	}
	if a.err != "" {
		out = append(out, alerts.Condition{Key: "error", Type: alerts.Error, Alert: alerts.Alert{
			Title: "Mining stopped", Message: a.err, Urgent: true,
		}})
	}
	if a.isStale() {
		out = append(out, alerts.Condition{Key: "stale", Type: alerts.Stale, Alert: alerts.Alert{
			Title: "No connection to Twitch", Message: "Campaigns could not be updated for over an hour.", Urgent: true,
		}})
	}
	if m.DropPausedOutside() {
		var names []string
		for _, o := range m.OutsideWatching() {
			if o.Kind == miner.OutsidePoints && !o.NoDrops {
				names = append(names, o.Name)
			}
		}
		out = append(out, alerts.Condition{Key: "outside", Type: alerts.Outside, Alert: alerts.Alert{
			Title: "Drop progress paused",
			Message: strings.Join(names, ", ") +
				" is open outside AutoLurk. Twitch counts drops on only one stream, so close it to continue.",
		}})
	}
	for _, item := range attentionOf(m) {
		typ, title := alerts.ClaimReward, "Claim your reward on Twitch"
		if item.kind == attentionLinkAccount {
			typ, title = alerts.LinkAccount, "Link your account to claim a drop"
		}
		out = append(out, alerts.Condition{Key: item.dropID, Permanent: true, Type: typ, Alert: alerts.Alert{
			Title: title, Message: fmt.Sprintf("%s (%s, %s)", item.rewards, item.campaign, item.game), Click: item.url,
		}})
	}
	return out
}

// maxUpdateAge allows for an hour of failed updates after the next one is due.
func maxUpdateAge(interval time.Duration) time.Duration { return max(staleAfter, interval+time.Hour) }

func (a *Account) isStale() bool {
	m := a.miner
	login := m.Login.State()
	if m.Settings.Paused || (!login.LoggedIn() && (login.Pending() || !a.alerts.HadLogin())) {
		return false
	}
	updated := m.LastUpdated()
	return time.Since(a.runningSince) > staleAfter && time.Since(a.loggedInSince) > staleAfter &&
		(updated.IsZero() || time.Since(updated) > maxUpdateAge(m.Intervals.CampaignUpdateInterval()))
}

func (a *Account) addLog(message string) {
	a.log.Info(message)
	entry := logEntry{Time: time.Now().UTC(), Message: message}
	a.entries = append(a.entries, entry)
	if len(a.entries) > maxLogEntries {
		a.entries = slices.Delete(a.entries, 0, len(a.entries)-maxLogEntries)
	}
	a.logRev++
	if err := a.logFile.append(entry, a.entries); err != nil {
		a.log.Warn("Saving the log failed", "error", err)
	}
}

func (a *Account) onDropClaimed(d *model.Drop) {
	a.inventoryRev++
	if slices.ContainsFunc(a.history, func(h claimedDrop) bool { return h.ID == d.ID }) {
		return
	}
	image := ""
	if len(d.Benefits) > 0 {
		image = d.Benefits[0].ImageURL
	}
	claimed := claimedDrop{
		ID: d.ID, ClaimedAt: time.Now().UTC(), Game: d.Campaign.Game.Name, Campaign: d.Campaign.Name,
		Rewards: d.RewardsText(), ImageURL: image,
	}
	a.history = slices.Insert(a.history, 0, claimed)
	if len(a.history) > maxHistoryEntries {
		a.history = a.history[:maxHistoryEntries]
	}
	a.historyRev++
	a.alerts.QueueClaim(alerts.Alert{Title: "Drop claimed", Message: fmt.Sprintf("%s (%s)", claimed.Rewards, claimed.Game)})
	a.trySave(store.WriteJSON(a.paths.history(), a.history))
}

func (a *Account) onPointsEarned(e miner.PointsEarned) {
	entry := a.earnedEntry(e.ChannelID, e.Login, e.Name)
	entry.Reasons[e.Reason] += e.Points
	a.savePoints()
}

func (a *Account) onStreakKept(ch *model.Channel) {
	a.earnedEntry(ch.ID, ch.Login, ch.Name()).StreaksKept++
	a.savePoints()
}

func (a *Account) earnedEntry(channelID int64, login, name string) *earnedPoints {
	now := time.Now().UTC()
	i := slices.IndexFunc(a.earned, func(e *earnedPoints) bool { return e.ChannelID == channelID })
	var entry *earnedPoints
	if i >= 0 {
		entry = a.earned[i]
	} else {
		entry = &earnedPoints{ChannelID: channelID, FirstEarned: now}
		a.earned = append(a.earned, entry)
	}
	if entry.Reasons == nil {
		entry.Reasons = map[string]int{}
	}
	entry.Login = login
	entry.Name = name
	entry.LastEarned = now
	return entry
}

func (a *Account) savePoints() {
	a.pointsRev++
	a.trySave(store.WriteJSON(a.paths.points(), a.earned))
}

func (a *Account) saveSettings() { a.trySave(a.miner.Settings.Save(a.paths.settings())) }

func (a *Account) trySave(err error) {
	if err != nil {
		a.addLog("Saving failed: " + err.Error())
	}
}

// ping returns once the account isn't blocked.
func (a *Account) ping() { a.miner.View(func() {}) }

func (a *Account) summary() accountDTO {
	var dto accountDTO
	a.miner.View(func() {
		login := a.miner.Login.State()
		s := a.getStatus()
		dto = accountDTO{
			ID: a.ID, Username: optString(a.currentName()), LoggedIn: login.LoggedIn(), State: s.State, Status: s.Status,
			Paused: s.Paused, AvatarURL: optString(a.avatarURL), Watching: s.Watching, Outside: s.Outside,
			DropPausedOutside: s.DropPausedOutside, Progress: s.Progress,
		}
	})
	return dto
}

// currentName is the username, also while logged out. Call it with the miner lock held.
func (a *Account) currentName() string {
	if name := a.miner.Login.State().Username; name != "" {
		return name
	}
	return a.username
}

func (a *Account) name() string {
	var name string
	a.miner.View(func() { name = a.currentName() })
	return name
}

// revokeLogin logs out, so that a removed account leaves no valid token behind.
func (a *Account) revokeLogin() {
	if !a.miner.Login.State().LoggedIn() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.miner.RevokeLogin(ctx); err != nil {
		a.log.Warn("Logging out failed", "error", err)
	}
}

// Status returns the account status, reused while no miner work has run.
func (a *Account) Status() *statusDTO {
	var s *statusDTO
	a.miner.View(func() { s = a.getStatus() })
	return s
}

// getStatus reuses the last status while no miner work has run, rebuilding it now and then for time-based fields.
func (a *Account) getStatus() *statusDTO {
	if a.status != nil && a.miner.Work() == a.statusWork && time.Since(a.statusBuiltAt) < statusMaxAge {
		return a.status
	}
	a.status = a.buildStatus()
	a.statusWork = a.miner.Work()
	a.statusBuiltAt = time.Now()
	return a.status
}

func (a *Account) buildStatus() *statusDTO {
	a.clearResolvedError()
	m := a.miner
	state, text := m.Activity(), m.Status()
	switch {
	case a.stopped:
		state, text = miner.ActivityError, "Mining stopped"
	case m.Login.State().Pending():
		state, text = miner.ActivityIdle, "Login needed"
	}
	s := &statusDTO{
		State:             state,
		Status:            text,
		Paused:            m.Settings.Paused,
		LastUpdated:       optTime(m.LastUpdated()),
		Error:             optString(a.err),
		Login:             loginOf(m),
		Progress:          progressOf(m.ProgressDrop()),
		Channels:          []channelDTO{},
		Watching:          []channelDTO{},
		PointsChannels:    []channelDTO{},
		Outside:           []outsideWatchDTO{},
		DropPausedOutside: m.DropPausedOutside(),
		SearchingBadge:    m.SearchingIdleBadge(),
		IdleTimer:         m.IdleTimerRunning(),
		IdlePointsTimer:   m.IdlePointsTimerRunning(),
		Websockets:        []websocketDTO{},
		InventoryRevision: a.inventoryRev,
		HistoryRevision:   a.historyRev,
		LogRevision:       a.logRev,
		PointsRevision:    a.pointsRev,
	}
	if s.Error == nil && a.isStale() {
		s.Error = new("Campaigns could not be updated for over an hour.")
	}
	if p := m.Pinned(); p != nil {
		s.Pinned = &pinDTO{ID: p.ID, Name: p.Name, Game: p.Game.Name}
	}
	for _, ch := range m.ChannelList() {
		if !ch.Is(m.DropChannel()) {
			s.Channels = append(s.Channels, channelOf(ch, m))
		}
	}
	for _, w := range m.Watched() {
		dto := channelOf(w.Channel, m)
		dto.Reason = new(w.Reason)
		s.Watching = append(s.Watching, dto)
	}
	for _, p := range m.PointsChannels() {
		s.PointsChannels = append(s.PointsChannels, channelOf(p.Channel, m))
	}
	for _, o := range m.OutsideWatching() {
		s.Outside = append(s.Outside, a.outsideWatch(o))
	}
	for _, w := range m.Websockets() {
		s.Websockets = append(s.Websockets, websocketDTO{Number: w.Number, Status: w.Status, Topics: w.Topics})
	}
	return s
}

func (a *Account) outsideWatch(o miner.OutsideWatch) outsideWatchDTO {
	m := a.miner
	var ch *model.Channel
	if i := slices.IndexFunc(m.ChannelList(), func(c *model.Channel) bool { return c.ID == o.ChannelID }); i >= 0 {
		ch = m.ChannelList()[i]
	} else if p := m.PointsChannel(o.ChannelID); p != nil {
		ch = p.Channel
	}
	dto := outsideWatchDTO{
		ChannelID: o.ChannelID, Login: o.Login, Name: o.Name, Kind: o.Kind, NoPoints: o.NoPoints, AvatarURL: avatarOf(o.Login, m),
		InPointsList: slices.ContainsFunc(m.Settings.PointsChannels, func(c settings.PointsChannelOptions) bool {
			return c.ID == o.ChannelID
		}),
	}
	if ch != nil {
		dto.Channel = new(channelOf(ch, m))
	}
	return dto
}

func (a *Account) campaigns() []campaignDTO {
	out := []campaignDTO{}
	a.miner.Do(func() {
		var list []*model.Campaign
		for _, c := range a.miner.Inventory() {
			if c.RequiredMinutes() > 0 {
				list = append(list, c)
			}
		}
		slices.SortStableFunc(list, func(x, y *model.Campaign) int { return compareDesc(x.IsPinned(), y.IsPinned()) })
		for _, c := range list {
			out = append(out, campaignOf(c, a.miner.Settings))
		}
	})
	return out
}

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

func (a *Account) historyList() []claimedDrop {
	out := []claimedDrop{}
	a.miner.Do(func() { out = append(out, a.history...) })
	return out
}

func (a *Account) earnedList() []earnedPointsDTO {
	out := []earnedPointsDTO{}
	a.miner.Do(func() {
		for _, e := range a.earned {
			out = append(out, earnedOf(e, a.miner))
		}
	})
	slices.SortStableFunc(out, func(x, y earnedPointsDTO) int { return y.Total - x.Total })
	return out
}

func (a *Account) logList() []logEntry {
	out := []logEntry{}
	a.miner.Do(func() { out = append(out, a.entries...) })
	return out
}

func (a *Account) settingsResponse() settingsResponse {
	var r settingsResponse
	a.miner.Do(func() {
		m := a.miner
		s := m.Settings
		dto := settingsDTO{
			MineBadges:          s.MineBadges,
			MineEmotes:          s.MineEmotes,
			MineGameItems:       s.MineGameItems,
			AvailableDropsCheck: s.AvailableDropsCheck,
			PriorityMode:        s.PriorityMode,
			Priority:            append([]string{}, s.Priority...),
			Exclude:             append([]string{}, s.Exclude...),
			BadgeChannels:       []channelEntryDTO{},
			FollowedBadges:      s.FollowedBadges,
			PointsChannels:      []pointsChannelOptionsDTO{},
			IdleBadges:          s.IdleBadges,
			IdlePoints:          s.IdlePoints,
		}
		r = settingsResponse{Games: []categoryDTO{}, BadgeChannels: []badgeChannelDTO{}, PointsChannels: []pointsChannelDTO{}}
		for _, c := range s.BadgeChannels {
			dto.BadgeChannels = append(dto.BadgeChannels, channelEntryOf(c))
			r.BadgeChannels = append(r.BadgeChannels, badgeChannelOf(c.ID, m))
		}
		for _, c := range s.PointsChannels {
			dto.PointsChannels = append(dto.PointsChannels, pointsChannelOptionsDTO{
				channelEntryDTO: channelEntryOf(c.ChannelEntry), Points: c.Points, Streak: c.Streak, Badge: c.Badge,
			})
			r.PointsChannels = append(r.PointsChannels, pointsChannelOf(c.ID, m))
		}
		r.Settings = dto
		seen := map[string]bool{}
		var games []*model.Campaign
		for _, c := range m.Inventory() {
			if !c.IsChannelBadge && !seen[c.Game.Name] {
				seen[c.Game.Name] = true
				games = append(games, c)
			}
		}
		slices.SortStableFunc(games, func(x, y *model.Campaign) int { return compareFold(x.Game.Name, y.Game.Name) })
		for _, c := range games {
			r.Games = append(r.Games, categoryOf(c.Game.Name, c.ImageURL))
		}
	})
	return r
}

// compareFold compares like an ordinal case-insensitive comparison.
func compareFold(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) }

// setIntervals applies the intervals of all accounts.
func (a *Account) setIntervals(i settings.Intervals) {
	a.miner.Do(func() {
		// A refresh restarts the campaign update timer.
		refresh := i.CampaignUpdateMinutes != a.miner.Intervals.CampaignUpdateMinutes
		a.miner.Intervals = i
		if refresh {
			a.miner.RefreshInventory()
		}
	})
}

// updateSettings applies the settings and returns an error message, or "" if they were saved.
func (a *Account) updateSettings(u settingsUpdate) string {
	var message string
	a.miner.Do(func() {
		m := a.miner
		s := m.Settings
		badgeChannels, ok := badgeEntries(u.BadgeChannels, s)
		if !ok {
			message = "A channel in the list is invalid. Reload the page."
			return
		}
		pointsChannels, ok := pointsChannelOptions(u.PointsChannels, s)
		if !ok {
			message = "A channel in the list is invalid. Reload the page."
			return
		}
		badgeIDs := func(list []settings.ChannelEntry) []int64 {
			ids := make([]int64, len(list))
			for i, c := range list {
				ids[i] = c.ID
			}
			return ids
		}
		pointsIDs := func(list []settings.PointsChannelOptions) []int64 {
			ids := make([]int64, len(list))
			for i, c := range list {
				ids[i] = c.ID
			}
			slices.Sort(ids)
			return slices.Compact(ids)
		}
		refresh := !slices.Equal(badgeIDs(badgeChannels), badgeIDs(s.BadgeChannels)) ||
			!slices.Equal(pointsIDs(pointsChannels), pointsIDs(s.PointsChannels)) ||
			(u.FollowedBadges && !s.FollowedBadges)
		key := func(c settings.PointsChannelOptions) [4]any { return [4]any{c.ID, c.Points, c.Streak, c.Badge} }
		orderChanged := !slices.EqualFunc(pointsChannels, s.PointsChannels, func(x, y settings.PointsChannelOptions) bool {
			return key(x) == key(y)
		})
		var badgeTicked []int64
		for _, c := range pointsChannels {
			if c.Badge && slices.ContainsFunc(s.PointsChannels, func(old settings.PointsChannelOptions) bool {
				return old.ID == c.ID && !old.Badge
			}) {
				badgeTicked = append(badgeTicked, c.ID)
			}
		}
		s.BadgeChannels = badgeChannels
		s.PointsChannels = pointsChannels
		s.FollowedBadges = u.FollowedBadges
		s.MineBadges = u.MineBadges
		s.MineEmotes = u.MineEmotes
		s.MineGameItems = u.MineGameItems
		s.AvailableDropsCheck = u.AvailableDropsCheck
		s.PriorityMode = u.PriorityMode
		s.Priority = names(u.Priority)
		s.Exclude = settings.SortedSet(names(u.Exclude))
		if u.IdleBadges != nil {
			idle := *u.IdleBadges
			idle.Normalize()
			if !idle.Equal(s.IdleBadges) {
				s.IdleBadges = idle
				m.ApplyIdleSettings()
			}
		}
		if u.IdlePoints != s.IdlePoints {
			s.IdlePoints = u.IdlePoints
			m.ApplyIdlePoints()
		}
		a.inventoryRev++
		a.saveSettings()
		switch {
		case refresh:
			m.RefreshInventory()
		case orderChanged:
			m.ApplyPointsOrder()
		default:
			a.scheduleApply()
		}
		m.CheckLiveBadges(badgeTicked)
	})
	return message
}

func names(list []string) []string {
	out := []string{}
	for _, n := range list {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func derefOr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// entry finds a stored entry, which keeps what Twitch reported; a new one takes the details the page looked up.
// It returns false if the entry isn't a channel.
func entry(id int64, login string, name, avatarURL *string, stored []settings.ChannelEntry) (settings.ChannelEntry, bool) {
	if i := slices.IndexFunc(stored, func(c settings.ChannelEntry) bool { return c.ID == id }); i >= 0 {
		return stored[i], true
	}
	if id <= 0 || channelLogin(login) != login {
		return settings.ChannelEntry{}, false
	}
	return settings.ChannelEntry{ID: id, Login: login, Name: derefOr(name), AvatarURL: derefOr(avatarURL)}, true
}

func badgeEntries(list *[]channelEntryDTO, s *settings.Settings) ([]settings.ChannelEntry, bool) {
	if list == nil {
		return s.BadgeChannels, true
	}
	out := []settings.ChannelEntry{}
	for _, dto := range *list {
		e, ok := entry(dto.ID, dto.Login, dto.Name, dto.AvatarURL, s.BadgeChannels)
		if !ok {
			return nil, false
		}
		if !slices.ContainsFunc(out, func(c settings.ChannelEntry) bool { return c.ID == e.ID }) {
			out = append(out, e)
		}
	}
	return out, true
}

func pointsChannelOptions(list *[]pointsChannelOptionsDTO, s *settings.Settings) ([]settings.PointsChannelOptions, bool) {
	if list == nil {
		return s.PointsChannels, true
	}
	stored := make([]settings.ChannelEntry, len(s.PointsChannels))
	for i, c := range s.PointsChannels {
		stored[i] = c.ChannelEntry
	}
	out := []settings.PointsChannelOptions{}
	for _, dto := range *list {
		e, ok := entry(dto.ID, dto.Login, dto.Name, dto.AvatarURL, stored)
		if !ok {
			return nil, false
		}
		if slices.ContainsFunc(out, func(c settings.PointsChannelOptions) bool { return c.ID == e.ID }) {
			continue
		}
		out = append(out, settings.PointsChannelOptions{ChannelEntry: e, Points: dto.Points, Streak: dto.Streak, Badge: dto.Badge})
	}
	return out, true
}

var loginRegex = regexp.MustCompile(`^[a-z0-9_]{1,25}$`)

// channelLogin accepts a channel name or a link to the channel. It returns "" for anything else.
func channelLogin(input string) string {
	text := strings.TrimSpace(input)
	if u, err := url.Parse(text); err == nil && u.IsAbs() {
		switch strings.ToLower(u.Hostname()) {
		case "twitch.tv", "www.twitch.tv", "m.twitch.tv":
			text = strings.Split(strings.Trim(u.Path, "/"), "/")[0]
		}
	}
	text = strings.ToLower(strings.TrimLeft(text, "@"))
	if !loginRegex.MatchString(text) {
		return ""
	}
	return text
}

// collectionSlug accepts the slug of a collection or a link to it. It returns "" for anything else.
func collectionSlug(input string) string {
	text := strings.TrimSpace(input)
	if u, err := url.Parse(text); err == nil && u.IsAbs() {
		switch strings.ToLower(u.Hostname()) {
		case "twitch.tv", "www.twitch.tv", "m.twitch.tv":
			rest, ok := strings.CutPrefix(u.Path, "/directory/collection/")
			if !ok {
				return ""
			}
			text = strings.Split(rest, "/")[0]
		}
	}
	return settings.CollectionSlug(text)
}

// scheduleApply applies the game settings after a short delay, so that quick changes apply once.
func (a *Account) scheduleApply() {
	if a.applyTimer != nil {
		a.applyTimer.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(applyDelay, func() {
		a.miner.Do(func() {
			if a.applyTimer == t {
				a.miner.ApplyGameSettings()
			}
		})
	})
	a.applyTimer = t
}

// logIn completes a pending login and returns an error message, or "" if it was accepted.
func (a *Account) logIn(redirectURL string) string {
	if !a.miner.Login.State().Pending() {
		return "No login is pending"
	}
	redirectURL = strings.TrimSpace(redirectURL)
	u, err := url.Parse(redirectURL)
	if err != nil || !u.IsAbs() || !strings.Contains(redirectURL, "access_token=") {
		return "This address doesn't contain a Twitch login"
	}
	if !a.miner.Login.Complete(u) {
		return "This address doesn't belong to the current login link"
	}
	return ""
}

func (a *Account) refresh() { a.miner.Do(a.miner.RefreshInventory) }

func (a *Account) pause() {
	a.miner.Do(func() {
		a.miner.Pause()
		a.saveSettings()
	})
}

func (a *Account) resume() {
	a.miner.Do(func() {
		a.miner.Resume()
		a.saveSettings()
	})
}

func (a *Account) pin(id string) bool {
	ok := false
	a.miner.Do(func() {
		c := a.miner.Campaign(id)
		if a.miner.Settings.Paused || c == nil || !c.CanPin() {
			return
		}
		a.miner.Pin(c)
		ok = true
	})
	return ok
}

func (a *Account) unpin() {
	a.miner.Do(func() {
		if a.miner.Settings.PinnedCampaign != "" {
			a.miner.Pin(nil)
		}
	})
}

// setIgnored ignores a campaign or a drop, or stops ignoring it. It returns false if it isn't in the inventory.
func (a *Account) setIgnored(campaign bool, id string, ignored bool) bool {
	found := false
	a.miner.Do(func() {
		m := a.miner
		s := m.Settings
		var name string
		set := &s.IgnoredDrops
		if campaign {
			c := m.Campaign(id)
			if c == nil {
				return
			}
			name = fmt.Sprintf("campaign %s (%s)", c.Name, c.Game.Name)
			set = &s.IgnoredCampaigns
		} else {
			var d *model.Drop
			for _, c := range m.Inventory() {
				if d = c.Drop(id); d != nil {
					break
				}
			}
			if d == nil {
				return
			}
			name = fmt.Sprintf("drop %s (%s)", d.RewardsText(), d.Campaign.Name)
		}
		found = true
		var changed bool
		if ignored {
			changed = settings.Add(set, id)
		} else {
			changed = settings.Remove(set, id)
		}
		if !changed {
			return
		}
		if ignored {
			m.Print("Ignoring " + name)
		} else {
			m.Print("No longer ignoring " + name)
		}
		a.inventoryRev++
		a.saveSettings()
		m.ApplyGameSettings()
	})
	return found
}

func twitchError(err error) string { return "Twitch couldn't be reached: " + err.Error() }

// lookUpChannel finds a channel by name or link.
func (a *Account) lookUpChannel(ctx context.Context, input string) (*channelEntryDTO, string) {
	login := channelLogin(input)
	if login == "" {
		return nil, "Enter a channel name or a link to the channel"
	}
	users, err := a.miner.LookUpLogins(ctx, []string{login})
	if err != nil {
		return nil, twitchError(err)
	}
	if len(users) == 0 {
		return nil, "There is no Twitch channel named " + login
	}
	var dto channelEntryDTO
	a.miner.Do(func() { dto = channelEntryOf(a.miner.Entry(users[0])) })
	return &dto, ""
}

// follows lists the channels the account follows.
func (a *Account) follows(ctx context.Context) ([]channelEntryDTO, string) {
	if !a.miner.Login.State().LoggedIn() {
		return nil, "Log in to Twitch first"
	}
	users, err := a.miner.Follows(ctx)
	if err != nil {
		return nil, twitchError(err)
	}
	out := []channelEntryDTO{}
	a.miner.Do(func() {
		for _, u := range users {
			out = append(out, channelEntryOf(a.miner.Entry(u)))
		}
	})
	return out, ""
}

func (a *Account) searchCategories(ctx context.Context, query string) ([]categoryDTO, string) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 {
		return []categoryDTO{}, ""
	}
	found, err := a.miner.SearchCategories(ctx, query)
	if err != nil {
		return nil, twitchError(err)
	}
	out := []categoryDTO{}
	for _, c := range found {
		out = append(out, categoryOf(c.Name, c.BoxArtURL))
	}
	return out, ""
}

func (a *Account) searchTags(ctx context.Context, query string) ([]string, string) {
	query = settings.CleanTag(query)
	if len([]rune(query)) < 2 {
		return []string{}, ""
	}
	found, err := a.miner.SearchTags(ctx, query)
	if err != nil {
		return nil, twitchError(err)
	}
	return found, ""
}

// collections lists the known collections, the ones Twitch recommends to the account first.
func (a *Account) collections(ctx context.Context) ([]settings.Collection, string) {
	found, err := a.miner.Collections(ctx)
	if err != nil {
		return nil, twitchError(err)
	}
	return found, ""
}

func (a *Account) lookUpCollection(ctx context.Context, input string) (*settings.Collection, string) {
	slug := collectionSlug(input)
	if slug == "" {
		return nil, "Pick a collection from the list or enter a link to it"
	}
	found, err := a.miner.LookUpCollection(ctx, slug)
	if err != nil {
		return nil, twitchError(err)
	}
	if found == nil {
		return nil, "There is no Twitch collection named " + slug + ". Pick one from the list or enter a link to it"
	}
	return found, ""
}

// addPointsChannel puts a channel on the channel points list and returns an error message, or "" if it's on the list.
func (a *Account) addPointsChannel(ctx context.Context, id int64) string {
	users, err := a.miner.LookUpUsers(ctx, []int64{id})
	if err != nil {
		return twitchError(err)
	}
	if len(users) == 0 {
		return "Twitch doesn't know this channel"
	}
	a.miner.Do(func() {
		s := a.miner.Settings
		if slices.ContainsFunc(s.PointsChannels, func(c settings.PointsChannelOptions) bool { return c.ID == id }) {
			return
		}
		e := a.miner.Entry(users[0])
		e.ID = id
		s.PointsChannels = append(s.PointsChannels, settings.NewPointsChannelOptions(e))
		a.inventoryRev++
		a.saveSettings()
		a.miner.RefreshInventory()
	})
	return ""
}

// skipIdleBadge returns false if the badge isn't being watched while idle.
func (a *Account) skipIdleBadge(campaignID string) bool {
	ok := false
	a.miner.Do(func() { ok = a.miner.SkipIdleBadge(campaignID) })
	return ok
}

// skipIdleTimer returns false if the timer isn't running.
func (a *Account) skipIdleTimer() bool {
	ok := false
	a.miner.Do(func() { ok = a.miner.SkipIdleTimer() })
	return ok
}

// watch switches to a listed channel. It returns false if the channel can't be watched.
func (a *Account) watch(channelID int64) bool {
	ok := false
	a.miner.Do(func() {
		m := a.miner
		i := slices.IndexFunc(m.ChannelList(), func(c *model.Channel) bool { return c.ID == channelID })
		if m.Settings.Paused || i < 0 || !m.ChannelList()[i].Online() {
			return
		}
		m.SwitchTo(m.ChannelList()[i])
		ok = true
	})
	return ok
}
