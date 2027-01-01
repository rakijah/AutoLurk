// Package miner mines drops, channel points and watch streaks for one account.
//
// All state of a Miner is guarded by its mutex. Its goroutines hold the lock while they
// touch state and release it around every network call and every wait, so other goroutines
// and the HTTP handlers see consistent state in between.
package miner

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
	"github.com/rakijah/autolurk/internal/twitch/pubsub"
)

const (
	watchInterval           = 20 * time.Second
	rewardPollInterval      = 10 * time.Minute
	uncountedLimit          = 10 * time.Minute // watching a reward Twitch doesn't count, before it's set aside
	maxDelayStep            = 30 * time.Second
	pointsRefreshInterval   = 2 * time.Minute
	websocketConnectTimeout = 10 * time.Second
	channelsPerGame         = 8
	maxRetryDelaySeconds    = 300
	stallSkip               = 30 * time.Minute
	channelsMaxAge          = 2 * time.Minute
)

var dropNotificationTypes = []string{"user_drop_reward_reminder_notification", "quests_viewer_reward_campaign_earned_emote"}

// State is a step of the run loop. Each step leads to the ones before it, so of several requests the highest is enough.
type State int

const (
	Idle State = iota
	ChannelSwitch
	ChannelsFetch
	ChannelsCleanup
	GamesUpdate
	InventoryFetch
	Restart
	Exit
)

type Activity string

const (
	ActivityDefault     Activity = "default"
	ActivityIdle        Activity = "idle"
	ActivityActive      Activity = "active"
	ActivityMaintenance Activity = "maintenance"
	ActivityError       Activity = "error"
)

type WatchReason string

const (
	ReasonNone   WatchReason = "none"
	ReasonDrop   WatchReason = "drop"
	ReasonStreak WatchReason = "streak"
	ReasonPoints WatchReason = "points"
	ReasonBadge  WatchReason = "badge" // a channel badge while there is no drop to mine
)

// Hooks are called with the miner lock held.
type Hooks struct {
	Output           func(message string)
	InventoryChanged func()
	PinChanged       func()
	DropClaimed      func(drop *model.Drop)
	PointsEarned     func(earned PointsEarned)
	StreakKept       func(channel *model.Channel)
	OwnAvatarChanged func(url string)
	// ChannelsChanged is called when the stored channel lists change, or what Twitch reports about their channels.
	ChannelsChanged func()
	LoginChanged    func()
}

// Watched is a watched channel with what it is watched for.
type Watched struct {
	Channel *model.Channel
	Reason  WatchReason
}

var errReload = errors.New("reload requested")

var errNotRunning = errors.New("the miner is not running")

// Miner mines for one account.
type Miner struct {
	mu   sync.Mutex
	work int64

	Settings    *settings.Settings
	Intervals   settings.Intervals
	Login       *twitch.Login
	sessionPath string
	cache       *CampaignCache
	hooks       Hooks
	log         *slog.Logger

	ctx context.Context
	tw  *twitch.Client
	// reportMinute is replaced in tests.
	reportMinute func(tw *twitch.Client, ctx context.Context, s twitch.WatchedStream) (bool, error)
	pool         *pubsub.Pool
	runCancel    context.CancelFunc
	maintCancel  context.CancelFunc
	fatal        error

	state               State
	requested           State
	stateChange         event
	watchingRestart     event
	watchingSet         event
	dropChannel         *model.Channel // requests the video, which earns drops and badges
	dropReason          WatchReason
	pointsSlots         []Watched // send the minute-watched event, which earns points and streaks
	channels            map[int64]*model.Channel
	channelList         []*model.Channel
	wantedGames         []model.Game
	drops               map[string]*model.Drop
	campaigns           map[string]*model.Campaign
	inventory           []*model.Campaign
	maintenanceTriggers []time.Time
	gameSettingsChanged bool
	refreshRequested    bool
	lastRewardPoll      time.Time
	lastRewardPollChan  int64
	uncountedSince      map[string]time.Time
	setAside            map[string]time.Time
	selected            *model.Channel
	idleReason          string
	unclaimedRewards    map[string]bool
	badgeChecks         map[int64]bool
	startedAt           time.Time
	reportedClaims      map[string]bool
	unknownBadges       map[int64]bool
	checkedBadges       map[int64]bool
	subBadges           map[int64]time.Time
	earnedBadges        map[string]bool
	idle                idleState
	idlePoints          idlePointsState
	listedCollections   listedCollections
	followed            []model.UserData
	topicChannels       map[int64]bool
	raidChannels        map[int64]bool
	channelsFetchedAt   time.Time
	stalled             map[int64]time.Time
	elsewhere           *elsewhere
	progressDropID      string
	progressMinutes     int
	progressAt          time.Time
	pausedOutside       bool
	outside             outsideWatching
	reporting           sync.Mutex
	noCampaignsMessage  string
	lastPointsRefresh   time.Time
	points              *channelPoints
	avatars             map[string]string
	avatarLookups       map[string]bool
	ownAvatarFetched    bool
	ownAvatar           string
	progress            progressTracker

	lastUpdated time.Time
	status      string
	activity    Activity
}

type elsewhere struct {
	channelID int64
	minutes   int
}

// New creates a miner. The hooks may be set until Run is called.
func New(s *settings.Settings, sessionPath string, cache *CampaignCache, log *slog.Logger) *Miner {
	m := &Miner{
		Settings:         s,
		Intervals:        settings.DefaultIntervals(),
		Login:            twitch.NewLogin(),
		sessionPath:      sessionPath,
		cache:            cache,
		log:              log,
		channels:         map[int64]*model.Channel{},
		drops:            map[string]*model.Drop{},
		campaigns:        map[string]*model.Campaign{},
		unclaimedRewards: map[string]bool{},
		badgeChecks:      map[int64]bool{},
		uncountedSince:   map[string]time.Time{},
		setAside:         map[string]time.Time{},
		startedAt:        time.Now(),
		reportedClaims:   map[string]bool{},
		unknownBadges:    map[int64]bool{},
		checkedBadges:    map[int64]bool{},
		subBadges:        map[int64]time.Time{},
		earnedBadges:     map[string]bool{},
		topicChannels:    map[int64]bool{},
		raidChannels:     map[int64]bool{},
		stalled:          map[int64]time.Time{},
		avatars:          map[string]string{},
		avatarLookups:    map[string]bool{},
		status:           "Idle",
		activity:         ActivityDefault,
		dropReason:       ReasonNone,
		reportMinute:     (*twitch.Client).SendMinuteWatched,
	}
	m.points = newChannelPoints(m)
	m.outside = newOutsideWatching()
	m.idle.source = twitchIdle{m}
	m.idle.skipped = map[int64]time.Time{}
	m.idlePoints.source = twitchIdle{m}
	m.idlePoints.skipped = map[int64]time.Time{}
	m.Login.OnUpdate = func() {
		m.lock()
		defer m.mu.Unlock()
		if m.hooks.LoginChanged != nil {
			m.hooks.LoginChanged()
		}
	}
	return m
}

// SetHooks sets the hooks. Call it before Run.
func (m *Miner) SetHooks(h Hooks) { m.hooks = h }

func (m *Miner) lock() {
	m.mu.Lock()
	m.work++
}

// View runs f with the lock held, without counting it as work.
func (m *Miner) View(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f()
}

// Do runs f with the lock held.
func (m *Miner) Do(f func()) {
	m.lock()
	defer m.mu.Unlock()
	f()
}

// Work counts the times the miner state may have changed. Call it within View.
func (m *Miner) Work() int64 { return m.work }

// unlocked runs f without the lock. It returns the context's error if the run ended meanwhile.
func (m *Miner) unlocked(ctx context.Context, f func() error) error {
	m.mu.Unlock()
	err := f()
	m.lock()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}

func (m *Miner) sleep(ctx context.Context, d time.Duration) error {
	return m.unlocked(ctx, func() error { return sleep(ctx, d) })
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// delayUntil waits until the wall clock reaches deadline, also across a suspended machine.
func (m *Miner) delayUntil(ctx context.Context, deadline time.Time) error {
	deadline = deadline.Round(0)
	for {
		remaining := deadline.Sub(time.Now().Round(0))
		if remaining <= 0 {
			return nil
		}
		if err := m.sleep(ctx, min(remaining, maxDelayStep)); err != nil {
			return err
		}
	}
}

// wait waits until the event is set, or the timeout passes if it is positive. It returns true if the event was set.
func (m *Miner) wait(ctx context.Context, e *event, timeout time.Duration) (bool, error) {
	c := e.channel()
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	set := false
	err := m.unlocked(ctx, func() error {
		select {
		case <-c:
			set = true
		case <-timer:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	})
	return set, err
}

func (m *Miner) gql(ctx context.Context, ops ...twitch.Op) ([]jsontext.Value, error) {
	// Without a run there is no client.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tw := m.tw
	var out []jsontext.Value
	err := m.unlocked(ctx, func() (err error) {
		out, err = tw.GQL(ctx, ops...)
		return err
	})
	return out, err
}

func (m *Miner) gql1(ctx context.Context, op twitch.Op) (jsontext.Value, error) {
	out, err := m.gql(ctx, op)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, &twitch.GQLError{Message: "Empty GQL response"}
	}
	return out[0], nil
}

func (m *Miner) anonGQL(ctx context.Context, ops ...twitch.Op) ([]jsontext.Value, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tw := m.tw
	var out []jsontext.Value
	err := m.unlocked(ctx, func() (err error) {
		out, err = anonChunks(ctx, tw, ops)
		return err
	})
	return out, err
}

func (m *Miner) anonGQL1(ctx context.Context, op twitch.Op) (jsontext.Value, error) {
	out, err := m.anonGQL(ctx, op)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return out[0], nil
}

// Print shows a message in the account's log.
func (m *Miner) Print(message string) {
	if m.hooks.Output != nil {
		m.hooks.Output(message)
	}
}

func (m *Miner) printf(format string, args ...any) { m.Print(fmt.Sprintf(format, args...)) }

func (m *Miner) logf(format string, args ...any) { m.log.Debug(fmt.Sprintf(format, args...)) }

// printUnlocked is the print function of code that runs without the lock.
func (m *Miner) printUnlocked(message string) {
	m.lock()
	defer m.mu.Unlock()
	m.Print(message)
}

func canceled(ctx context.Context) bool { return ctx.Err() != nil }

// goRun runs f on its own goroutine with the lock held, reporting its error.
func (m *Miner) goRun(ctx context.Context, f func(ctx context.Context) error) {
	go func() {
		m.lock()
		defer m.mu.Unlock()
		if err := f(ctx); err != nil && !canceled(ctx) {
			m.logf("%v", err)
			m.printf("Error: %v", err)
		}
	}()
}

// goCritical runs f on its own goroutine with the lock held. An error ends the run.
func (m *Miner) goCritical(ctx context.Context, f func(ctx context.Context) error) {
	go func() {
		m.lock()
		defer m.mu.Unlock()
		if err := f(ctx); err != nil && !canceled(ctx) {
			if m.fatal == nil {
				m.fatal = err
			}
			if m.runCancel != nil {
				m.runCancel()
			}
		}
	}()
}

// changeState requests a step. It stays requested while another step runs.
func (m *Miner) changeState(state State) {
	m.requested = max(m.requested, state)
	m.stateChange.set()
}

// next continues with a step once the current one is done.
func (m *Miner) next(state State) {
	m.state = state
	m.stateChange.set()
}

// applyRequests picks the step to run from the next one and the requested ones.
func (m *Miner) applyRequests() {
	m.state = max(m.state, m.requested)
	m.requested = Idle
	if m.state == Restart || m.state == Exit {
		return
	}
	switch {
	case m.Settings.Paused:
		// Requested refreshes stay pending until Resume.
		m.state = Idle
	case m.refreshRequested:
		m.state = InventoryFetch
	case m.gameSettingsChanged && m.state != InventoryFetch:
		m.state = GamesUpdate
	}
}

// ApplyGameSettings reapplies what to mine. Call it within Do.
func (m *Miner) ApplyGameSettings() {
	m.gameSettingsChanged = true
	m.stateChange.set()
}

// RefreshInventory fetches the campaigns again. Call it within Do.
func (m *Miner) RefreshInventory() {
	m.refreshRequested = true
	m.stateChange.set()
}

// Pinned is the pinned campaign, if it is in the inventory.
func (m *Miner) Pinned() *model.Campaign {
	if m.Settings.PinnedCampaign == "" {
		return nil
	}
	return m.campaigns[m.Settings.PinnedCampaign]
}

func (m *Miner) pinChanged() {
	if m.hooks.PinChanged != nil {
		m.hooks.PinChanged()
	}
}

// Pin mines the campaign before all others; nil unpins. Call it within Do.
func (m *Miner) Pin(c *model.Campaign) {
	if c == nil {
		m.Settings.PinnedCampaign = ""
		m.pinChanged()
		m.Print("Campaign unpinned")
	} else {
		m.Settings.PinnedCampaign = c.ID
		m.pinChanged()
		m.printf("Mining now: %s (%s)", c.Name, c.Game.Name)
	}
	m.ApplyGameSettings()
}

// Pause stops all contact with Twitch, including the websockets, until Resume. Call it within Do.
func (m *Miner) Pause() {
	if m.Settings.Paused {
		return
	}
	m.Settings.Paused = true
	m.Print("Mining paused")
	m.idlePoints.waitingSince = time.Time{}
	m.stopWatching()
	if pool := m.pool; pool != nil {
		pool.Disconnect()
	}
	if m.state != Restart && m.state != Exit {
		m.changeState(Idle)
	}
}

// Resume continues mining after Pause. Call it within Do.
func (m *Miner) Resume() {
	if !m.Settings.Paused {
		return
	}
	m.Settings.Paused = false
	m.Print("Mining resumed")
	m.RefreshInventory()
}

// SwitchTo watches the channel for drops. Call it within Do.
func (m *Miner) SwitchTo(ch *model.Channel) {
	m.selected = ch
	m.changeState(ChannelSwitch)
}

// ApplyPointsOrder applies a new order of the channel points list. Call it within Do.
func (m *Miner) ApplyPointsOrder() {
	m.points.reorder()
	m.syncChannelTopics()
	m.requestSwitch()
}

func (m *Miner) requestSwitch() {
	if m.state != Restart && m.state != Exit {
		m.changeState(ChannelSwitch)
	}
}

// RevokeLogin logs out. Call it without the lock.
func (m *Miner) RevokeLogin(ctx context.Context) error {
	var tw *twitch.Client
	m.View(func() { tw = m.tw })
	if tw == nil {
		return nil
	}
	return tw.Auth.Revoke(ctx)
}

// Run mines until ctx ends or an error stops the miner. Call it without the lock.
func (m *Miner) Run(ctx context.Context) error {
	m.lock()
	defer m.mu.Unlock()
	for {
		runCtx, cancel := context.WithCancel(ctx)
		m.runCancel = cancel
		m.fatal = nil
		err := m.runOnce(runCtx)
		cancel()
		m.shutdown(runCtx)
		m.runCancel = nil
		switch {
		case errors.Is(err, errReload):
			continue
		case ctx.Err() != nil:
			return nil
		case m.fatal != nil:
			return m.fatal
		default:
			return err
		}
	}
}

func (m *Miner) shutdown(ctx context.Context) {
	m.stopWatching()
	if m.maintCancel != nil {
		m.maintCancel()
		m.maintCancel = nil
	}
	if pool := m.pool; pool != nil {
		m.mu.Unlock()
		pool.Stop(true)
		m.lock()
	}
	m.pool = nil
	for _, ch := range m.channels {
		ch.Remove()
	}
	for _, p := range m.points.channels {
		p.Channel.Remove()
	}
	clear(m.channels)
	m.channelList = nil
	clear(m.drops)
	clear(m.campaigns)
	m.inventory = nil
	m.inventoryChanged()
	m.wantedGames = nil
	m.maintenanceTriggers = nil
	if m.tw != nil {
		m.tw.Close()
	}
	m.tw = nil
	_ = ctx
}

func (m *Miner) inventoryChanged() {
	if m.hooks.InventoryChanged != nil {
		m.hooks.InventoryChanged()
	}
}

func (m *Miner) runOnce(ctx context.Context) error {
	m.ctx = ctx
	m.state, m.requested = Idle, Idle
	m.ownAvatarFetched = false
	m.idle.noOutsideSince, m.idle.nextSearch, m.idle.waiting = time.Time{}, time.Time{}, nil
	m.idle.searchNow = false
	m.idlePoints.waitingSince, m.idlePoints.nextSearch, m.idlePoints.empty = time.Time{}, time.Time{}, 0
	tw := twitch.NewClient(twitch.AndroidApp, m.Login, &twitch.SessionStore{Path: m.sessionPath}, m.printUnlocked)
	m.tw = tw
	m.topicChannels = map[int64]bool{}
	m.raidChannels = map[int64]bool{}
	m.pool = pubsub.NewPool(tw.Auth, tw.UserAgent(), func(format string, args ...any) { m.log.Debug(fmt.Sprintf(format, args...)) })
	tw.Auth.OnExpired = func() {
		m.goRun(ctx, func(ctx context.Context) error {
			return m.unlocked(ctx, func() error { return tw.Auth.Validate(ctx) })
		})
	}
	if err := m.logIn(ctx, tw.Auth.Validate); err != nil {
		return err
	}
	if !m.Settings.Paused {
		pool := m.pool
		if err := m.unlocked(ctx, func() error { return pool.Start(ctx) }); err != nil {
			return err
		}
	}
	m.goCritical(ctx, m.watchLoop)
	m.goRun(ctx, m.singleChannelLoop)
	m.goRun(ctx, m.idleLoop)
	userID := tw.Auth.UserID()
	if err := m.pool.AddTopics(
		pubsub.NewTopic(pubsub.UserDrops, userID, m.handler(ctx, m.processDrops)),
		pubsub.NewTopic(pubsub.UserNotifications, userID, m.handler(ctx, m.processNotifications)),
		pubsub.NewTopic(pubsub.UserPoints, userID, m.handler(ctx, m.processPoints)),
	); err != nil {
		return err
	}
	steps := 0
	fullCleanup := false
	m.next(InventoryFetch)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.applyRequests()
		exit, err := m.step(ctx, &fullCleanup)
		if errors.Is(err, errReload) {
			return err
		}
		if exit {
			return nil
		}
		if err != nil {
			if canceled(ctx) {
				return ctx.Err()
			}
			if err := m.waitForRetry(ctx, err, twitch.Backoff(maxRetryDelaySeconds, 3, &steps)); err != nil {
				return err
			}
			continue
		}
		steps = 0
		if (m.state == Idle || m.isWatching()) && len(m.wantedGames) > 0 && !m.Settings.Paused {
			set, err := m.wait(ctx, &m.stateChange, m.Intervals.SearchInterval())
			if err != nil {
				return err
			}
			if !set {
				m.changeState(ChannelsFetch)
			}
		} else if _, err := m.wait(ctx, &m.stateChange, 0); err != nil {
			return err
		}
	}
}

// logIn validates the login until it works.
func (m *Miner) logIn(ctx context.Context, validate func(context.Context) error) error {
	steps := 0
	for {
		// The campaigns are fetched after the login anyway, so a refresh only skips the current wait.
		m.refreshRequested = false
		err := m.unlocked(ctx, func() error { return validate(ctx) })
		if err == nil {
			return nil
		}
		if canceled(ctx) {
			return ctx.Err()
		}
		if err := m.waitForRetry(ctx, err, twitch.Backoff(maxRetryDelaySeconds, 3, &steps)); err != nil {
			return err
		}
	}
}

func (m *Miner) step(ctx context.Context, fullCleanup *bool) (bool, error) {
	switch m.state {
	case Idle:
		m.activity = ActivityIdle
		switch {
		case m.Settings.Paused:
			m.status = "Paused"
		case m.idleReason != "":
			m.status = m.idleReason
		default:
			m.status = "Idle"
		}
		m.idleReason = ""
		m.stopWatching()
		m.stateChange.reset()
		if m.idle.searchNow {
			m.idle.wake.set()
		}

	case InventoryFetch:
		m.refreshRequested = false
		m.activity = ActivityMaintenance
		if err := m.connectWebsockets(ctx); err != nil {
			return false, err
		}
		if err := m.fetchInventory(ctx); err != nil {
			return false, err
		}
		if err := m.fetchOwnAvatar(ctx); err != nil {
			return false, err
		}
		m.next(GamesUpdate)

	case GamesUpdate:
		m.gameSettingsChanged = false
		for _, c := range append([]*model.Campaign(nil), m.inventory...) {
			if c.Upcoming() {
				continue
			}
			for _, d := range append([]*model.Drop(nil), c.Drops...) {
				if d.CanClaim() {
					if _, err := m.claimDrop(ctx, d); err != nil {
						return false, err
					}
				}
			}
		}
		m.updateWantedGames()
		*fullCleanup = true
		m.restartWatching()
		m.next(ChannelsCleanup)

	case ChannelsCleanup:
		m.status = "Cleaning up channels..."
		m.cleanupChannels(*fullCleanup)
		*fullCleanup = false
		if len(m.wantedGames) > 0 {
			m.noCampaignsMessage = ""
			m.next(ChannelsFetch)
			break
		}
		priorityOnly := m.Settings.PriorityMode == settings.PriorityOnly
		var message string
		switch {
		case priorityOnly && len(m.Settings.Priority) == 0:
			m.idleReason = "The priority list is empty"
			message = "The priority list is empty. Add games to it or choose to mine all games in Settings."
		case priorityOnly:
			m.idleReason = "No active campaigns for the games in the priority list"
			message = "No active campaigns for the games in the priority list. To mine other games too, choose to mine all games in Settings."
		default:
			m.idleReason = "No active campaigns to mine"
			message = "No active campaigns to mine drops for. Waiting for an active campaign..."
		}
		if message != m.noCampaignsMessage {
			m.Print(message)
		}
		m.noCampaignsMessage = message
		if len(m.points.channels) > 0 || m.idle.badge != nil || len(m.idlePoints.channels) > 0 {
			m.next(ChannelSwitch)
		} else {
			m.next(Idle)
		}

	case ChannelsFetch:
		m.status = "Gathering channels..."
		if err := m.fetchChannels(ctx); err != nil {
			return false, err
		}
		m.next(ChannelSwitch)

	case ChannelSwitch:
		m.status = "Switching the channel..."
		m.switchChannel()

	case Restart:
		return false, errReload

	case Exit:
		m.activity = ActivityDefault
		m.status = "Exiting..."
		return true, nil
	}
	return false, nil
}

func (m *Miner) connectWebsockets(ctx context.Context) error {
	if m.Settings.Paused {
		return nil
	}
	pool := m.pool
	return m.unlocked(ctx, func() error {
		connectCtx, cancel := context.WithTimeout(ctx, websocketConnectTimeout)
		defer cancel()
		if err := pool.Start(connectCtx); err != nil && ctx.Err() == nil {
			m.log.Debug("Websockets are not connected, continuing without them")
		}
		return nil
	})
}

func (m *Miner) waitForRetry(ctx context.Context, err error, delay time.Duration) error {
	m.logf("%v", err)
	secs := max(1, int(delay.Round(time.Second)/time.Second))
	m.printf("Update failed, retrying in %d seconds: %v", secs, err)
	m.status = "Update failed, retrying..."
	if !m.isWatching() {
		m.activity = ActivityIdle
	} else {
		m.activity = ActivityActive
	}
	deadline := time.Now().Add(time.Duration(secs) * time.Second)
	for time.Now().Before(deadline) && !m.refreshRequested && m.state != Restart && m.state != Exit {
		if err := m.sleep(ctx, time.Second); err != nil {
			return err
		}
	}
	return nil
}

func (m *Miner) maintenance(ctx context.Context) error {
	// Only the wall clock counts, like in delayUntil, or the loop would spin after a clock jump.
	nextPeriod := time.Now().Add(m.Intervals.CampaignUpdateInterval()).Round(0)
	for time.Now().Before(nextPeriod) {
		nextTrigger := nextPeriod
		for len(m.maintenanceTriggers) > 0 && !m.maintenanceTriggers[0].After(nextTrigger) {
			nextTrigger = m.maintenanceTriggers[0]
			m.maintenanceTriggers = m.maintenanceTriggers[1:]
		}
		m.logf("Maintenance task waiting until: %s", nextTrigger.Local().Format(time.TimeOnly))
		if err := m.delayUntil(ctx, nextTrigger); err != nil {
			return err
		}
		if !time.Now().Before(nextPeriod) {
			break
		}
		// A campaign started or ended, so the games to mine may have changed.
		if !nextTrigger.Equal(nextPeriod) {
			m.changeState(GamesUpdate)
		}
	}
	m.changeState(InventoryFetch)
	return nil
}

// handler runs a topic handler with the lock held.
func (m *Miner) handler(ctx context.Context, f func(ctx context.Context, target int64, message jsontext.Value) error) func(int64, jsontext.Value) {
	return func(target int64, message jsontext.Value) {
		m.lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err := f(ctx, target, message); err != nil && !canceled(ctx) {
			m.logf("%v", err)
			m.printf("Error: %v", err)
		}
	}
}

var avatarSize = regexp.MustCompile(`-\d+x\d+\.`)

func (m *Miner) setAvatar(login, url string) {
	// Sources return 50x50 or 150x150; the pages show at most 40px.
	if url == "" {
		return
	}
	replaced := false
	m.avatars[login] = avatarSize.ReplaceAllStringFunc(url, func(s string) string {
		if replaced {
			return s
		}
		replaced = true
		return "-70x70."
	})
}

// Avatar is the profile image URL of a login, if known.
func (m *Miner) Avatar(login string) string { return m.avatars[login] }

func (m *Miner) channelsChanged() {
	if m.hooks.ChannelsChanged != nil {
		m.hooks.ChannelsChanged()
	}
}

// updateEntry applies what Twitch reports about a user to a stored channel and returns true if anything changed.
func (m *Miner) updateEntry(entry *settings.ChannelEntry, user model.UserData) bool {
	login := user.Login
	m.setAvatar(login, user.ProfileImageURL)
	return entry.Update(login, user.DisplayName, m.avatars[login])
}

// Entry copies what Twitch reports about a user into a new stored channel. Call it within Do.
func (m *Miner) Entry(user model.UserData) settings.ChannelEntry {
	entry := settings.ChannelEntry{ID: int64(user.ID)}
	m.updateEntry(&entry, user)
	return entry
}

// State accessors; call them within View.

func (m *Miner) Status() string                       { return m.status }
func (m *Miner) Activity() Activity                   { return m.activity }
func (m *Miner) LastUpdated() time.Time               { return m.lastUpdated }
func (m *Miner) Inventory() []*model.Campaign         { return m.inventory }
func (m *Miner) ChannelList() []*model.Channel        { return m.channelList }
func (m *Miner) ProgressDrop() *model.Drop            { return m.progress.drop }
func (m *Miner) UnknownBadgeChannels() map[int64]bool { return m.unknownBadges }
func (m *Miner) CheckedBadgeChannels() map[int64]bool { return m.checkedBadges }

// SubBadges returns the end of the active subscriber badges by channel.
func (m *Miner) SubBadges() map[int64]time.Time { return m.subBadges }

// Websockets describes the PubSub websockets.
func (m *Miner) Websockets() []pubsub.Status {
	if m.pool == nil {
		return nil
	}
	return m.pool.Statuses()
}

// Watched lists the channel watched for a drop or badge, then up to two watched for points and streaks. A channel can be
// in both.
func (m *Miner) Watched() []Watched {
	var out []Watched
	if m.dropChannel != nil {
		out = append(out, Watched{m.dropChannel, m.dropReason})
	}
	return append(out, m.pointsSlots...)
}

func (m *Miner) isWatching() bool { return m.dropChannel != nil || len(m.pointsSlots) > 0 }

// PointsSlot returns the slot that watches the channel for points or a streak.
func (m *Miner) PointsSlot(channelID int64) (Watched, bool) {
	i := slices.IndexFunc(m.pointsSlots, func(w Watched) bool { return w.Channel.ID == channelID })
	if i < 0 {
		return Watched{}, false
	}
	return m.pointsSlots[i], true
}

// DropChannel returns the channel watched for a drop or badge, nil if there is none.
func (m *Miner) DropChannel() *model.Channel { return m.dropChannel }

// Campaign finds a campaign of the inventory.
func (m *Miner) Campaign(id string) *model.Campaign { return m.campaigns[id] }
