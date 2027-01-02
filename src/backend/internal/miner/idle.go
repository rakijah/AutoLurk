package miner

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

const (
	// How many lists of streams are looked up at once.
	idleStreamLists = 20
	// A collection has more streams than the list of a category.
	idleCollectionLists = 5
	idleCheckInterval   = 30 * time.Second
	// A channel opened outside AutoLurk is only noticed by its watch points, which arrive about every 5 minutes.
	idleDelay = 6 * time.Minute
	// How long to wait after a search without a result.
	idleSearchInterval = 30 * time.Minute
	// How long to wait after a search that failed.
	idleRetryInterval = 5 * time.Minute
	idlePollInterval  = 3 * time.Minute
	// Twitch reports watched minutes a little late.
	idleReportDelay = 5 * time.Minute
)

// idleBadge is a channel badge to earn while there is no drop to mine.
type idleBadge struct {
	user     model.UserData
	campaign *model.Campaign
	channel  *model.Channel

	polledAt   time.Time
	minutes    int
	progressAt time.Time
}

func (b *idleBadge) drop() *model.Drop {
	if d := b.campaign.FirstDrop(); d != nil {
		return d
	}
	return b.campaign.Drops[0]
}

func (b *idleBadge) watchedMinutes() int {
	minutes := 0
	for _, d := range b.campaign.Drops {
		minutes += d.RealCurrentMinutes
	}
	return minutes
}

// canStillFinish reports whether a drop is left that can be finished before it ends.
func (b *idleBadge) canStillFinish() bool {
	limit := time.Now().Add(-idleReportDelay)
	return slices.ContainsFunc(b.campaign.Drops, func(d *model.Drop) bool {
		return d.CanEarn(nil, false) && !limit.Add(time.Duration(d.RemainingMinutes())*time.Minute).After(d.EndsAt)
	})
}

// isWaiting reports whether the minutes of a drop are watched, but Twitch hasn't given it yet.
func (b *idleBadge) isWaiting() bool {
	return slices.ContainsFunc(b.campaign.Drops, func(d *model.Drop) bool {
		return d.RewardStatus == model.RewardEarned || d.RewardStatus == model.RewardClaimable
	})
}

type idleState struct {
	source idleSource
	// noOutsideSince is when the last outside stream ended or AutoLurk started to look for one.
	noOutsideSince time.Time
	nextSearch     time.Time
	// skipped are the channels to leave out of the search until the given time.
	skipped map[int64]time.Time
	// badge is the one to watch, nil if there is none.
	badge *idleBadge
	// waiting are the badges no longer watched that Twitch hasn't given yet.
	waiting []*idleBadge
	// searchNow makes the idle loop search as soon as the miner is idle. It stays set until the search is done.
	searchNow bool
	// checkTags is set while the tags of the watched stream have to be checked against changed settings.
	checkTags bool
	wake      event
	// message is the last printed search result, empty after a badge was found.
	message string
}

// idleSource looks up what the search for an idle badge needs.
type idleSource interface {
	users(ctx context.Context, ids []int64) ([]model.UserData, error)
	recommendedCategories(ctx context.Context) ([]string, error)
	// streams returns the live channels of the categories that match the settings, in the order of the categories and
	// best first in each.
	streams(ctx context.Context, categories []string) ([]model.UserData, error)
	recommendedCollections(ctx context.Context) ([]string, error)
	// collectionStreams is like streams for the slugs of collections.
	collectionStreams(ctx context.Context, slugs []string) ([]model.UserData, error)
	// streamTags returns the tags of the live channels.
	streamTags(ctx context.Context, ids []int64) (map[int64]streamTags, error)
	badges(ctx context.Context, channelIDs []string) (ownedCampaignsResponse, error)
	progress(ctx context.Context, channelID int64) (channelProgressResponse, error)
	playback(ctx context.Context, login string) (playbackToken, error)
	// stream returns nil if the channel is offline.
	stream(ctx context.Context, ch *model.Channel) (*model.LiveStream, error)
}

type twitchIdle struct{ m *Miner }

var _ idleSource = twitchIdle{}

func (t twitchIdle) users(ctx context.Context, ids []int64) ([]model.UserData, error) {
	return t.m.lookUpUsers(ctx, ids)
}

func (t twitchIdle) recommendedCategories(ctx context.Context) ([]string, error) {
	data, err := t.m.gql1(ctx, twitch.RecommendedCategories)
	if err != nil {
		return nil, err
	}
	list, _ := twitch.Decode[recommendedCategoriesData](data)
	return list.names(), nil
}

type recommendedCategoriesData struct {
	Games *struct {
		Edges []struct {
			Node *model.GameData `json:"node"`
		} `json:"edges"`
	} `json:"games"`
}

func (d recommendedCategoriesData) names() []string {
	if d.Games == nil {
		return nil
	}
	var out []string
	for _, e := range d.Games.Edges {
		if e.Node != nil && e.Node.Name != "" {
			out = append(out, e.Node.Name)
		}
	}
	return out
}

type recommendedStreamsData struct {
	Game *struct {
		Streams *struct {
			Edges []struct {
				Node *struct {
					Tags        streamTags      `json:"freeformTags"`
					Broadcaster *model.UserData `json:"broadcaster"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"streams"`
	} `json:"game"`
}

// users returns the channels without an excluded tag, which Twitch can't filter by.
func (d recommendedStreamsData) users(excludedTags []string) []model.UserData {
	if d.Game == nil || d.Game.Streams == nil {
		return nil
	}
	var out []model.UserData
	for _, e := range d.Game.Streams.Edges {
		if e.Node != nil && e.Node.Broadcaster != nil && !slices.ContainsFunc(excludedTags, e.Node.Tags.has) {
			out = append(out, *e.Node.Broadcaster)
		}
	}
	return out
}

func (t twitchIdle) streams(ctx context.Context, categories []string) ([]model.UserData, error) {
	var ops []twitch.Op
	for _, category := range categories {
		for _, vars := range idleStreamVars(t.m.Settings.IdleBadges, category) {
			ops = append(ops, twitch.RecommendedStreams.With(vars))
		}
	}
	responses, err := t.m.gql(ctx, ops...)
	if err != nil {
		return nil, err
	}
	lists := make([][]model.UserData, len(responses))
	for i, r := range responses {
		data, _ := twitch.Decode[recommendedStreamsData](r)
		lists[i] = data.users(t.m.Settings.IdleBadges.ExcludedTags)
	}
	var out []model.UserData
	for _, category := range chunks(lists, max(1, len(lists)/max(1, len(categories)))) {
		out = append(out, interleave(category)...)
	}
	return out, nil
}

type streamTagsData struct {
	Users []*struct {
		ID     twitch.Int `json:"id"`
		Stream *struct {
			Tags streamTags `json:"freeformTags"`
		} `json:"stream"`
	} `json:"users"`
}

func (d streamTagsData) tags() map[int64]streamTags {
	out := map[int64]streamTags{}
	for _, u := range d.Users {
		if u != nil && u.Stream != nil {
			out[int64(u.ID)] = u.Stream.Tags
		}
	}
	return out
}

func (t twitchIdle) streamTags(ctx context.Context, ids []int64) (map[int64]streamTags, error) {
	out := map[int64]streamTags{}
	for _, part := range chunks(idStrings(ids), 100) {
		r, err := t.m.anonGQL1(ctx, twitch.StreamTags.With(twitch.Vars{"ids": part}))
		if err != nil {
			return nil, err
		}
		data, ok := twitch.Data[streamTagsData](r)
		if !ok || data.Users == nil {
			return nil, &twitch.GQLError{Message: "Twitch didn't return the stream tags"}
		}
		maps.Copy(out, data.tags())
	}
	return out, nil
}

func (t twitchIdle) badges(ctx context.Context, channelIDs []string) (ownedCampaignsResponse, error) {
	return t.m.fetchOwnedCampaigns(ctx, channelIDs)
}

func (t twitchIdle) progress(ctx context.Context, channelID int64) (channelProgressResponse, error) {
	return t.m.channelProgress(ctx, channelID)
}

func (t twitchIdle) playback(ctx context.Context, login string) (playbackToken, error) {
	return t.m.fetchPlaybackToken(ctx, login)
}

func (t twitchIdle) stream(ctx context.Context, ch *model.Channel) (*model.LiveStream, error) {
	return t.m.getStream(ctx, ch)
}

func (m *Miner) idleLoop(ctx context.Context) error {
	for {
		woken, err := m.wait(ctx, &m.idle.wake, idleCheckInterval)
		if err != nil {
			return err
		}
		m.idle.wake.reset()
		m.pollWaitingBadges(ctx)
		if err := m.checkIdlePoints(ctx); err != nil {
			if canceled(ctx) {
				return ctx.Err()
			}
			m.logf("Search for idle points failed: %v", err)
			if len(m.idlePoints.channels) == 0 {
				m.printIdlePointsResult(fmt.Sprintf("The search for a channel to earn points on failed, retrying in %.0f minutes", idleRetryInterval.Minutes()))
			}
		}
		err = m.checkIdle(ctx)
		if woken && !m.idle.wake.isSet {
			m.idle.searchNow = false
		}
		if err != nil {
			if canceled(ctx) {
				return ctx.Err()
			}
			m.logf("Search for an idle badge failed: %v", err)
			m.printIdleResult(fmt.Sprintf("The search for a channel badge failed, retrying in %.0f minutes", idleRetryInterval.Minutes()))
		}
	}
}

// printIdleResult prints why no idle badge is watched, but not again after each search.
func (m *Miner) printIdleResult(message string) {
	if message != m.idle.message {
		m.Print(message)
	}
	m.idle.message = message
}

// idleAllowed is true while an idle badge may be watched if there is no drop to mine.
func (m *Miner) idleAllowed() bool {
	return m.Settings.IdleBadges.Enabled && !m.Settings.Paused && !m.dropTakenOutside()
}

func (m *Miner) dropTakenOutside() bool { return m.outside.drop != nil || m.outside.takesDrop() }

// dropSlotFree is true while nothing but an idle badge may use the drop slot.
func (m *Miner) dropSlotFree() bool {
	return m.idleAllowed() && !m.lastUpdated.IsZero() && (m.dropChannel == nil || m.dropReason == ReasonBadge)
}

// needsIdleBadge is true while there is no drop to mine and no idle badge yet.
func (m *Miner) needsIdleBadge() bool {
	// The next drop may still be looked up otherwise.
	settled := m.state == Idle || m.state == ChannelSwitch && m.isWatching() && !m.stateChange.isSet
	return m.dropSlotFree() && settled && m.idle.badge == nil
}

// checkIdle looks for a badge once there is no drop to mine and no outside stream took the drop slot for a while.
// switchChannel decides whether to watch it.
func (m *Miner) checkIdle(ctx context.Context) error {
	if m.Settings.Paused || m.lastUpdated.IsZero() || m.dropTakenOutside() {
		m.idle.noOutsideSince = time.Time{}
		return nil
	}
	now := time.Now()
	if m.idle.noOutsideSince.IsZero() {
		m.idle.noOutsideSince = now
	}
	if !m.needsIdleBadge() ||
		now.Sub(m.idle.noOutsideSince) < idleDelay || now.Before(m.idle.nextSearch) {
		return nil
	}
	m.idle.nextSearch = now.Add(idleSearchInterval)
	badge, err := m.findIdleBadge(ctx, m.idle.source)
	if err != nil {
		m.idle.nextSearch = time.Now().Add(idleRetryInterval)
		return err
	}
	if badge == nil {
		m.printIdleResult(fmt.Sprintf("No channel badge to earn was found with your idle badge settings, searching again every %.0f minutes", idleSearchInterval.Minutes()))
		return nil
	}
	user := badge.user
	badge.channel = model.UserChannel(int64(user.ID), user.Login, user.DisplayName)
	stream, err := m.idle.source.stream(ctx, badge.channel)
	if err != nil {
		m.idle.nextSearch = time.Now().Add(idleRetryInterval)
		return err
	}
	m.idle.nextSearch = time.Time{}
	if stream == nil {
		m.skipIdle(badge.channel.ID)
		if m.idle.searchNow {
			m.idle.wake.set()
		}
		return nil
	}
	// Something else may have come up during the search.
	if !m.dropSlotFree() {
		return nil
	}
	badge.channel.Stream = stream
	badge.minutes = badge.watchedMinutes()
	badge.progressAt = time.Now()
	m.setAvatar(user.Login, user.ProfileImageURL)
	m.idle.badge = badge
	m.idle.message = ""
	m.requestSwitch()
	return nil
}

// idleChannel returns the channel of the idle badge, nil if there is none to watch.
func (m *Miner) idleChannel() *model.Channel {
	b := m.idle.badge
	if b == nil {
		return nil
	}
	if !m.idleAllowed() || !b.channel.Online() || !b.campaign.Active() {
		m.clearIdleBadge()
		return nil
	}
	return b.channel
}

func (m *Miner) clearIdleBadge() {
	if b := m.idle.badge; b != nil {
		b.channel.Remove()
		m.idle.badge = nil
		if b.isWaiting() {
			m.idle.waiting = append(slices.DeleteFunc(m.idle.waiting, func(w *idleBadge) bool {
				return w.campaign.ID == b.campaign.ID
			}), b)
		}
	}
}

// ApplyIdleSettings searches again with changed settings, or stops if idle badges were turned off. Call it within Do.
func (m *Miner) ApplyIdleSettings() {
	m.idle.message = ""
	m.idle.nextSearch = time.Time{}
	m.idle.checkTags = true
	if b := m.idle.badge; b != nil {
		// The next check is due right away.
		b.polledAt = time.Time{}
		m.requestSwitch()
	}
}

// withoutExcludedTags removes the channels whose stream has a tag on the blacklist.
func (m *Miner) withoutExcludedTags(ctx context.Context, src idleSource, users []model.UserData) ([]model.UserData, error) {
	if len(users) == 0 || len(m.Settings.IdleBadges.ExcludedTags) == 0 {
		return users, nil
	}
	ids := make([]int64, len(users))
	for i, u := range users {
		ids[i] = int64(u.ID)
	}
	tags, err := src.streamTags(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []model.UserData
	for _, u := range users {
		if !slices.ContainsFunc(m.Settings.IdleBadges.ExcludedTags, tags[int64(u.ID)].has) {
			out = append(out, u)
		}
	}
	return out, nil
}

// trackIdleBadge updates the progress of the watched idle badge and stops watching once there is nothing left to earn,
// it doesn't progress or changed settings exclude the stream.
func (m *Miner) trackIdleBadge(ctx context.Context) error {
	b := m.idle.badge
	if b == nil || time.Since(b.polledAt) < idlePollInterval {
		return nil
	}
	err := m.pollIdleBadge(ctx, b)
	if canceled(ctx) {
		return ctx.Err()
	}
	if m.idle.badge != b {
		return err
	}
	if err == nil {
		m.displayDrop(b.drop(), false)
		// The minutes start over with the next repeat of a badge.
		if minutes := b.watchedMinutes(); minutes != b.minutes {
			b.minutes = minutes
			b.progressAt = time.Now()
		}
		if b.minutes > 0 && m.Settings.AddStartedBadge(settings.StartedBadge{
			CampaignID: b.campaign.ID, Channel: m.Entry(b.user), EndsAt: b.campaign.EndsAt,
		}) {
			m.channelsChanged()
		}
	}
	excluded := false
	if m.idle.checkTags {
		m.idle.checkTags = false
		allowed, tagsErr := m.withoutExcludedTags(ctx, m.idle.source, []model.UserData{b.user})
		if canceled(ctx) {
			return ctx.Err()
		}
		if tagsErr != nil {
			m.idle.checkTags = true
		}
		err = cmp.Or(err, tagsErr)
		if m.idle.badge != b {
			return err
		}
		excluded = tagsErr == nil && len(allowed) == 0
	}
	switch {
	case b.campaign.Finished():
		m.finishIdleBadge(b.campaign)
		m.stopIdleBadge()
	case excluded:
		m.printf("The stream of %s has a tag on the blacklist, looking for another channel", b.channel.Name())
		m.skipIdle(b.channel.ID)
		m.stopIdleBadge()
	case !b.canStillFinish():
		m.stopIdleBadge()
	case time.Since(b.progressAt) >= m.Intervals.StallTimeout()+idlePollInterval:
		m.printf("No badge progress on %s, looking for another channel", b.channel.Name())
		m.skipIdle(b.channel.ID)
		m.stopIdleBadge()
	}
	return err
}

// pollIdleBadge applies the progress Twitch reports and reports earned badges.
func (m *Miner) pollIdleBadge(ctx context.Context, b *idleBadge) error {
	b.polledAt = time.Now()
	progress, err := m.idle.source.progress(ctx, int64(b.user.ID))
	if err != nil {
		return err
	}
	progress.applyTo(b.campaign)
	for _, d := range b.campaign.Drops {
		m.noteRewardClaim(d)
	}
	return nil
}

// pollWaitingBadges checks whether Twitch has given the badges whose minutes are watched.
func (m *Miner) pollWaitingBadges(ctx context.Context) {
	if m.Settings.Paused {
		return
	}
	for _, b := range slices.Clone(m.idle.waiting) {
		if time.Since(b.polledAt) < rewardPollInterval {
			continue
		}
		err := m.pollIdleBadge(ctx, b)
		if canceled(ctx) {
			return
		}
		if err != nil {
			m.logf("Badge progress check failed for channel: %s\n%v", b.channel.Name(), err)
		}
		if b.campaign.Finished() {
			m.finishIdleBadge(b.campaign)
		}
		if !b.campaign.Active() || !b.isWaiting() {
			m.idle.waiting = slices.DeleteFunc(m.idle.waiting, func(w *idleBadge) bool { return w == b })
		}
	}
}

// WaitingBadges are the badges earned while idle that Twitch hasn't given yet. Call it within View.
func (m *Miner) WaitingBadges() []*model.Campaign {
	var out []*model.Campaign
	for _, b := range m.idle.waiting {
		if m.campaigns[b.campaign.ID] == nil {
			out = append(out, b.campaign)
		}
	}
	return out
}

func (m *Miner) finishIdleBadge(c *model.Campaign) {
	m.earnedBadges[c.ID] = true
	m.Settings.RemoveStartedBadge(c.ID)
	m.channelsChanged()
}

// skipIdle leaves the channel out of the search for a while. It can still be watched for drops.
func (m *Miner) skipIdle(channelID int64) { m.idle.skipped[channelID] = time.Now().Add(stallSkip) }

// SkipIdleBadge never watches the badge while idle again and looks for another one. It returns false if the badge isn't
// being watched. Call it within Do.
func (m *Miner) SkipIdleBadge(campaignID string) bool {
	b := m.idle.badge
	if b == nil || b.campaign.ID != campaignID {
		return false
	}
	m.Settings.AddSeenBadge(settings.SeenBadge{CampaignID: campaignID, ChannelID: b.channel.ID, EndsAt: b.campaign.EndsAt})
	m.Settings.RemoveStartedBadge(campaignID)
	m.printf("Skipping the channel badge of %s", b.channel.Name())
	m.channelsChanged()
	m.stopIdleBadge()
	m.restartWatching()
	return true
}

// SearchingIdleBadge is true from the end of an idle badge or a skipped idle timer until a badge is watched or none was
// found. Call it within View.
func (m *Miner) SearchingIdleBadge() bool {
	return m.dropChannel == nil && !m.Settings.Paused && (m.idle.searchNow || m.idle.badge != nil)
}

// IdleTimerRunning is true while the search for an idle badge waits for outside streams to be noticed. Call it within
// View.
func (m *Miner) IdleTimerRunning() bool {
	since := m.idle.noOutsideSince
	return m.needsIdleBadge() && !m.idle.searchNow && (since.IsZero() || time.Since(since) < idleDelay)
}

// SkipIdleTimer searches for an idle badge and channels for the points slots right away. It returns false if neither
// search is waiting. Call it within Do.
func (m *Miner) SkipIdleTimer() bool {
	badge, points := m.IdleTimerRunning(), m.IdlePointsTimerRunning()
	if points {
		m.idlePoints.waitingSince = time.Now().Add(-idleDelay)
		m.idlePoints.nextSearch = time.Time{}
		m.idlePoints.message = ""
		m.idle.wake.set()
	}
	if !badge {
		return points
	}
	m.idle.noOutsideSince = time.Now().Add(-idleDelay)
	m.idle.nextSearch = time.Time{}
	m.idle.message = ""
	m.idle.searchNow = true
	m.idle.wake.set()
	return true
}

// stopIdleBadge stops watching the badge and looks for another one right away.
func (m *Miner) stopIdleBadge() {
	m.idle.searchNow = true
	m.stopDrop()
	m.requestSwitch()
}

// idleStreamVars returns the variables of each request for the streams of a category. Twitch only returns streams
// with all tags of a request, so matching any of them takes one request per tag.
func idleStreamVars(s settings.IdleBadges, category string) []twitch.Vars {
	request := func(tags []string) twitch.Vars {
		options := twitch.Vars{}
		if len(s.Languages) > 0 {
			options["broadcasterLanguages"] = s.Languages
		}
		if len(tags) > 0 {
			options["freeformTags"] = tags
		}
		return twitch.Vars{"category": category, "options": options}
	}
	if s.MatchAllTags || len(s.Tags) == 0 {
		return []twitch.Vars{request(s.Tags)}
	}
	out := make([]twitch.Vars, len(s.Tags))
	for i, tag := range s.Tags {
		out[i] = request([]string{tag})
	}
	return out
}

// interleave returns the first user of each list, then the second of each and so on, without duplicates.
func interleave(lists [][]model.UserData) []model.UserData {
	var out []model.UserData
	seen := map[twitch.Int]bool{}
	for i, more := 0, true; more; i++ {
		more = false
		for _, list := range lists {
			if i >= len(list) {
				continue
			}
			more = true
			if u := list[i]; !seen[u.ID] {
				seen[u.ID] = true
				out = append(out, u)
			}
		}
	}
	return out
}

// findIdleBadge returns a badge that was already started, or else the first one that can be earned in the order of
// the categories and then the collections. It returns nil if there is none. A failed lookup is only returned if no badge was found.
func (m *Miner) findIdleBadge(ctx context.Context, src idleSource) (*idleBadge, error) {
	started, failed := m.startedUsers(ctx, src)
	if failed != nil && !isGQLError(failed) {
		return nil, failed
	}
	badge, err := m.pickIdleBadge(ctx, src, started)
	if badge != nil || err != nil && !isGQLError(err) {
		return badge, err
	}
	failed = cmp.Or(failed, err)
	categories, err := m.idleCategories(ctx, src)
	if err != nil && !isGQLError(err) {
		return nil, err
	}
	failed = cmp.Or(failed, err)
	checked := map[twitch.Int]bool{}
	listsPerCategory := len(idleStreamVars(m.Settings.IdleBadges, ""))
	search := func(names []string, size int, streams func(context.Context, []string) ([]model.UserData, error)) (*idleBadge, error) {
		for _, part := range chunks(names, size) {
			found, err := streams(ctx, part)
			if err != nil {
				if !isGQLError(err) {
					return nil, err
				}
				m.logf("Streams for idle badges unavailable in %s: %v", strings.Join(part, ", "), err)
				failed = cmp.Or(failed, err)
				continue
			}
			var users []model.UserData
			for _, u := range found {
				if !checked[u.ID] {
					checked[u.ID] = true
					users = append(users, u)
				}
			}
			badge, err := m.pickIdleBadge(ctx, src, users)
			if badge != nil || err != nil && !isGQLError(err) {
				return badge, err
			}
			failed = cmp.Or(failed, err)
		}
		return nil, nil
	}
	badge, err = search(categories, idleStreamLists/listsPerCategory, src.streams)
	if badge != nil || err != nil {
		return badge, err
	}
	collections, err := m.idleCollections(ctx, src)
	if err != nil && !isGQLError(err) {
		return nil, err
	}
	failed = cmp.Or(failed, err)
	badge, err = search(collections, idleCollectionLists, src.collectionStreams)
	if badge != nil || err != nil {
		return badge, err
	}
	return nil, failed
}

// startedUsers looks up the channels of the started badges, which may have been renamed. Streams with a tag on the
// blacklist are left out.
func (m *Miner) startedUsers(ctx context.Context, src idleSource) ([]model.UserData, error) {
	if len(m.Settings.StartedBadges) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(m.Settings.StartedBadges))
	for i, b := range m.Settings.StartedBadges {
		ids[i] = b.Channel.ID
	}
	users, err := src.users(ctx, ids)
	if err != nil {
		m.logf("Channels of started badges unavailable: %v", err)
		return nil, err
	}
	changed := false
	for i := range m.Settings.StartedBadges {
		entry := &m.Settings.StartedBadges[i].Channel
		if j := slices.IndexFunc(users, func(u model.UserData) bool { return int64(u.ID) == entry.ID }); j >= 0 {
			changed = m.updateEntry(entry, users[j]) || changed
		}
	}
	if changed {
		m.channelsChanged()
	}
	allowed, err := m.withoutExcludedTags(ctx, src, users)
	if err != nil {
		m.logf("Stream tags of started badges unavailable: %v", err)
	}
	return allowed, err
}

// idleCategories returns the categories to search, without the ones on the blacklist. The ones from the settings are
// also returned if looking up the recommended ones failed.
func (m *Miner) idleCategories(ctx context.Context, src idleSource) ([]string, error) {
	names := slices.Clone(m.Settings.IdleBadges.Categories)
	var failed error
	if m.Settings.IdleBadges.RecommendedCategories {
		recommended, err := src.recommendedCategories(ctx)
		if err != nil {
			if !isGQLError(err) {
				return nil, err
			}
			m.logf("Recommended categories unavailable: %v", err)
			failed = err
		}
		names = append(names, recommended...)
	}
	var out []string
	for _, name := range names {
		same := func(other string) bool { return strings.EqualFold(name, other) }
		if !slices.ContainsFunc(out, same) && !slices.ContainsFunc(m.Settings.Exclude, same) {
			out = append(out, name)
		}
	}
	return out, failed
}

// pickIdleBadge returns the badge of the first user that has one that can still be earned. A failed lookup is only
// returned if no badge was found.
func (m *Miner) pickIdleBadge(ctx context.Context, src idleSource, users []model.UserData) (*idleBadge, error) {
	var ids []string
	for _, u := range users {
		id, now := int64(u.ID), time.Now()
		if !m.stalled[id].After(now) && !m.idle.skipped[id].After(now) {
			ids = append(ids, idString(id))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	owned, err := src.badges(ctx, ids)
	if err != nil {
		return nil, err
	}
	campaigns := map[twitch.Int][]model.OwnedCampaign{}
	for _, o := range owned.Owned {
		if o.Channel != nil {
			campaigns[o.Channel.ID] = o.Campaigns
		}
	}
	var failed error
	for _, user := range users {
		// The badges of listed channels, the ones removed from the list and skipped ones have been seen.
		for _, data := range m.newBadges(user, campaigns[user.ID]) {
			if m.earnedBadges[data.ID] {
				continue
			}
			c, err := model.NewCampaign(m.Settings, data, nil)
			if err != nil {
				m.logf("Skipping malformed campaign %s: %v", data.ID, err)
				continue
			}
			if !c.CanEarn(nil, false) {
				continue
			}
			progress, err := src.progress(ctx, int64(user.ID))
			if err != nil {
				if !isGQLError(err) {
					return nil, err
				}
				m.logf("Badge progress unavailable for %s: %v", user.Login, err)
				failed = cmp.Or(failed, err)
				continue
			}
			progress.applyTo(c)
			if c.Finished() {
				m.noteStartedBadge(c)
				m.earnedBadges[c.ID] = true
			}
			if !c.CanFinish() {
				continue
			}
			token, err := src.playback(ctx, user.Login)
			if err != nil {
				if !isGQLError(err) {
					return nil, err
				}
				m.logf("Playback unavailable for %s: %v", user.Login, err)
				failed = cmp.Or(failed, err)
				break
			}
			// Channels can block banned accounts from watching.
			if reason, forbidden := token.forbidden(); forbidden {
				m.logf("Skipping %s, which can't be watched: %s", user.Login, reason)
				m.skipIdle(int64(user.ID))
				break
			}
			return &idleBadge{user: user, campaign: c}, nil
		}
	}
	return nil, failed
}

// noteStartedBadge reports a badge that Twitch gave after it was last watched.
func (m *Miner) noteStartedBadge(c *model.Campaign) {
	if !slices.ContainsFunc(m.Settings.StartedBadges, func(b settings.StartedBadge) bool { return b.CampaignID == c.ID }) {
		return
	}
	for _, d := range c.Drops {
		m.unclaimedRewards[d.ID] = true
		m.noteRewardClaim(d)
	}
	m.finishIdleBadge(c)
}

// applyTo applies the progress to the drops of a channel badge.
func (r channelProgressResponse) applyTo(c *model.Campaign) {
	for _, data := range r.Campaigns {
		if data.ID != c.ID {
			continue
		}
		for _, group := range data.RewardGroups {
			if d := c.Drop(group.ID); d != nil {
				d.ApplyRewardProgress(group.Self, group.repeats())
			}
		}
	}
}
