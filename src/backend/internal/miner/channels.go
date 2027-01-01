package miner

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
	"github.com/rakijah/autolurk/internal/twitch/pubsub"
)

const (
	onlineDelay           = 120 * time.Second
	minuteWatchedInterval = 59 * time.Second
)

var urlKeyRegex = regexp.MustCompile(`"url": ?".+}",`)

func streamOp(ch *model.Channel) twitch.Op {
	return twitch.GetStreamInfo.With(twitch.Vars{"channel": ch.Login})
}

// readStreamUser reads a GetStreamInfo response. The user is nil if Twitch doesn't know the channel;
// ok is false if Twitch failed to answer.
func readStreamUser(response jsontext.Value) (user *model.StreamUser, ok bool) {
	var r struct {
		Data *struct {
			User *model.StreamUser `json:"user"`
		} `json:"data"`
		Errors []jsontext.Value `json:"errors"`
	}
	if json.Unmarshal(response, &r) != nil || r.Data == nil {
		return nil, false
	}
	user = r.Data.User
	if len(r.Errors) > 0 && (user == nil || user.Stream == nil) {
		return nil, false
	}
	return user, true
}

// streamUsers returns the users of the GetStreamInfo responses by channel ID, leaving out channels
// Twitch failed to answer for. There is one response per channel.
func streamUsers(channels []*model.Channel, responses []jsontext.Value) map[int64]*model.StreamUser {
	users := map[int64]*model.StreamUser{}
	for i, r := range responses {
		user, ok := readStreamUser(r)
		if !ok {
			continue
		}
		if user != nil && int64(user.ID) != channels[i].ID {
			// The login belongs to someone else now.
			user = nil
		}
		users[channels[i].ID] = user
	}
	return users
}

type availableDropsData struct {
	Channel *struct {
		ID        twitch.Int `json:"id"`
		Campaigns []struct {
			ID string `json:"id"`
		} `json:"viewerDropCampaigns"`
	} `json:"channel"`
}

func (a availableDropsData) campaignIDs() []string {
	if a.Channel == nil {
		return nil
	}
	ids := make([]string, len(a.Channel.Campaigns))
	for i, c := range a.Channel.Campaigns {
		ids[i] = c.ID
	}
	return ids
}

func (m *Miner) newStream(user model.StreamUser) *model.LiveStream {
	return model.StreamFromUser(user, !m.Settings.AvailableDropsCheck)
}

// applyStatus applies a GetStreamInfo user to the channel; nil means Twitch doesn't know the channel.
func (m *Miner) applyStatus(ch *model.Channel, user *model.StreamUser, availableDrops map[int64][]string) {
	if user == nil {
		ch.Stream = nil
	} else {
		m.setAvatar(ch.Login, user.ProfileImageURL)
		m.externalUpdate(ch, *user, availableDrops)
	}
	ch.StatusChecked = true
}

// externalUpdate sets the stream of the channel. availableDrops has the campaigns per looked up channel.
func (m *Miner) externalUpdate(ch *model.Channel, user model.StreamUser, availableDrops map[int64][]string) {
	if user.Stream == nil {
		ch.Stream = nil
		return
	}
	ch.Stream = m.nextStream(ch, user, availableDrops)
}

// nextStream reads the stream of a live channel. Without looked up campaigns it has drops if the current stream had them.
func (m *Miner) nextStream(ch *model.Channel, user model.StreamUser, availableDrops map[int64][]string) *model.LiveStream {
	stream := m.newStream(user)
	if !stream.DropsEnabled {
		if ids, ok := availableDrops[ch.ID]; ok {
			stream.DropsEnabled = m.checkDropsEnabled(ch, ids)
		} else {
			stream.DropsEnabled = keepsDrops(ch.Stream, stream)
		}
	}
	return stream
}

// keepsDrops reports whether the stream had drops at the last check and still has the same game.
func keepsDrops(before, after *model.LiveStream) bool {
	return before != nil && before.DropsEnabled && before.BroadcastID == after.BroadcastID && keyOf(before.Game) == keyOf(after.Game)
}

func (m *Miner) checkDropsEnabled(ch *model.Channel, campaignIDs []string) bool {
	return slices.ContainsFunc(campaignIDs, func(id string) bool {
		c, ok := m.campaigns[id]
		return ok && c.CanEarn(ch, true)
	})
}

func (m *Miner) getStream(ctx context.Context, ch *model.Channel) (*model.LiveStream, error) {
	r, err := m.anonGQL1(ctx, streamOp(ch))
	if err == nil && r == nil {
		err = &twitch.GQLError{Message: "Empty response"}
	}
	if err != nil {
		if canceled(ctx) {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("channel: %s: %w", ch.Login, err)
	}
	user, ok := readStreamUser(r)
	if !ok {
		return nil, fmt.Errorf("channel: %s: %w", ch.Login, &twitch.GQLError{Message: "Twitch didn't return the stream"})
	}
	if user == nil {
		return nil, nil
	}
	if ch.DisplayName == "" {
		ch.DisplayName = user.DisplayName
	}
	if user.Stream == nil {
		return nil, nil
	}
	availableDrops, err := m.lookUpDrops(ctx, []int64{ch.ID})
	if err != nil {
		if canceled(ctx) {
			return nil, ctx.Err()
		}
		m.logf("Available drops check failed for channel: %s\n%v", ch.Login, err)
	}
	return m.nextStream(ch, *user, availableDrops), nil
}

func (m *Miner) updateStream(ctx context.Context, ch *model.Channel) error {
	before := ch.Stream
	after, err := m.getStream(ctx, ch)
	if err != nil {
		return err
	}
	ch.Stream = after
	m.onChannelUpdate(ch, before, after)
	return nil
}

// checkOnline looks up the stream after a delay, giving Twitch time to set it up.
func (m *Miner) checkOnline(ch *model.Channel) {
	if ch.PendingCheck != nil || m.ctx == nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	pending := &model.PendingCheck{Cancel: cancel}
	ch.PendingCheck = pending
	m.goRun(ctx, func(ctx context.Context) error {
		defer cancel()
		if err := m.sleep(ctx, onlineDelay); err != nil {
			return err
		}
		if ch.PendingCheck == pending {
			ch.PendingCheck = nil
		}
		return m.updateStream(ctx, ch)
	})
}

func (m *Miner) setOffline(ch *model.Channel) {
	ch.Remove()
	if ch.Online() {
		before := ch.Stream
		ch.Stream = nil
		m.onChannelUpdate(ch, before, nil)
	}
}

// parseError reads the error of a JSON answer where a playlist was expected. ok is false if the text isn't JSON.
func parseError(text []byte) (message string, ok bool) {
	trimmed := bytes.TrimLeft(text, " \t\r\n")
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	var v any
	if json.Unmarshal(trimmed, &v) != nil {
		return "", false
	}
	if arr, isArr := v.([]any); isArr {
		v = nil
		if len(arr) > 0 {
			v = arr[0]
		}
	}
	if obj, isObj := v.(map[string]any); isObj {
		if e, has := obj["error"]; has && e != nil {
			if s, isStr := e.(string); isStr {
				return s, true
			}
			raw, _ := json.Marshal(e)
			return string(raw), true
		}
	}
	return "", true
}

type playbackToken struct {
	Value     string `json:"value"`
	Signature string `json:"signature"`
}

// forbidden returns why the account may not watch the channel, like CHANNEL_RESTRICTED_BANNED_USER.
func (t playbackToken) forbidden() (reason string, ok bool) {
	var value struct {
		Authorization struct {
			Forbidden bool   `json:"forbidden"`
			Reason    string `json:"reason"`
		} `json:"authorization"`
	}
	if json.Unmarshal([]byte(t.Value), &value) != nil {
		return "", false
	}
	return value.Authorization.Reason, value.Authorization.Forbidden
}

func (m *Miner) fetchPlaybackToken(ctx context.Context, login string) (playbackToken, error) {
	data, err := m.gql1(ctx, twitch.PlaybackAccessToken.With(twitch.Vars{"login": login}))
	if err != nil {
		return playbackToken{}, err
	}
	out, _ := twitch.Decode[struct {
		Token playbackToken `json:"streamPlaybackAccessToken"`
	}](data)
	return out.Token, nil
}

func (m *Miner) getStreamURL(ctx context.Context, ch *model.Channel, stream *model.LiveStream) (string, error) {
	if stream.StreamURL != "" {
		return stream.StreamURL, nil
	}
	token, err := m.fetchPlaybackToken(ctx, ch.Login)
	if err != nil {
		return "", err
	}
	playlist := fmt.Sprintf("https://usher.ttvnw.net/api/channel/hls/%s.m3u8?sig=%s&token=%s",
		ch.Login, escapeData(token.Signature), escapeData(token.Value))
	tw := m.tw
	var resp *twitch.Response
	if err := m.unlocked(ctx, func() (err error) {
		resp, err = tw.Try(ctx, http.MethodGet, playlist, false)
		return err
	}); err != nil {
		return "", err
	}
	if resp.Status >= 500 {
		return "", fmt.Errorf("the playlist server answered %d", resp.Status)
	}
	if message, ok := parseError(resp.Body); ok {
		m.logf("Stream URL get error: %q", message)
		m.streamRefused(ch)
		return "", nil
	}
	lines := strings.Split(strings.TrimSpace(string(resp.Body)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if !isAbsURL(last) {
		return "", nil
	}
	stream.StreamURL = last
	return last, nil
}

// streamRefused treats the channel as offline. The search for an idle badge skips it for a while.
func (m *Miner) streamRefused(ch *model.Channel) {
	if b := m.idle.badge; b != nil && b.channel == ch {
		m.skipIdle(ch.ID)
	}
	m.setOffline(ch)
}

func escapeData(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// sendVideo requests the stream like a player does. It returns false if the channel wasn't watched.
func (m *Miner) sendVideo(ctx context.Context, ch *model.Channel) (bool, error) {
	stream := ch.Stream
	if stream == nil {
		return false, nil
	}
	streamURL, err := m.getStreamURL(ctx, ch, stream)
	if err != nil || streamURL == "" {
		return false, err
	}
	if ok, err := m.requestStream(ctx, streamURL); err != nil || !ok {
		// The URL may have expired.
		stream.StreamURL = ""
		return false, err
	}
	return true, nil
}

// requestStream requests the stream and its chunks once, so that a dead server doesn't hold up the watch loop.
func (m *Miner) requestStream(ctx context.Context, streamURL string) (bool, error) {
	tw := m.tw
	var resp *twitch.Response
	if err := m.unlocked(ctx, func() (err error) {
		resp, err = tw.Try(ctx, http.MethodGet, streamURL, true)
		return err
	}); err != nil {
		return false, err
	}
	if resp.Status >= 400 {
		return false, nil
	}
	chunks := urlKeyRegex.ReplaceAll(resp.Body, nil)
	if message, ok := parseError(chunks); ok {
		if message != "" {
			m.logf("Send watch error: %q", message)
		}
		return false, nil
	}
	var chunkURLs []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(chunks)), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "http") {
			chunkURLs = append(chunkURLs, line)
		}
	}
	for _, chunkURL := range chunkURLs {
		var head *twitch.Response
		if err := m.unlocked(ctx, func() (err error) {
			head, err = tw.Try(ctx, http.MethodHead, chunkURL, false)
			return err
		}); err != nil {
			return false, err
		}
		if head.Status != http.StatusOK {
			return false, nil
		}
	}
	return true, nil
}

// sendMinuteWatched reports a watched minute once it's due. It returns false if Twitch didn't accept it. The error is
// only set when the context is canceled.
func (m *Miner) sendMinuteWatched(ctx context.Context, ch *model.Channel) (bool, error) {
	stream := ch.Stream
	if stream == nil {
		return false, nil
	}
	if time.Since(ch.LastMinuteWatched) < minuteWatchedInterval {
		return true, nil
	}
	watched := twitch.WatchedStream{ChannelID: ch.ID, Login: ch.Login, BroadcastID: stream.BroadcastID}
	if stream.Game != nil {
		watched.GameID, watched.Game = stream.Game.ID, stream.Game.Name
	}
	tw := m.tw
	var sent bool
	err := m.unlocked(ctx, func() (err error) {
		sent, err = m.reportMinute(tw, ctx, watched)
		return err
	})
	switch {
	case canceled(ctx):
		return false, ctx.Err()
	case err != nil:
		m.logf("Minute-watched failed for channel %s: %v", ch.Login, err)
		return false, nil
	case !sent:
		m.logf("Minute-watched rejected for channel: %s", ch.Login)
		return false, nil
	}
	ch.LastMinuteWatched = time.Now()
	return true, nil
}

// orderedChannels is a set of channels by ID that keeps the order they were added in.
type orderedChannels struct {
	byID  map[int64]*model.Channel
	order []*model.Channel
}

func newOrderedChannels() *orderedChannels {
	return &orderedChannels{byID: map[int64]*model.Channel{}}
}

func (s *orderedChannels) add(ch *model.Channel) {
	if _, ok := s.byID[ch.ID]; !ok {
		s.byID[ch.ID] = ch
		s.order = append(s.order, ch)
	}
}

func (s *orderedChannels) has(ch *model.Channel) bool {
	_, ok := s.byID[ch.ID]
	return ok
}

type gameKey struct {
	set bool
	id  int64
}

func keyOf(g *model.Game) gameKey {
	if g == nil {
		return gameKey{}
	}
	return gameKey{true, g.ID}
}

func (m *Miner) fetchChannels(ctx context.Context) error {
	// While a drop is mined, only games that would be mined before it are searched.
	var current *model.Channel
	if w := m.dropWatching(); w != nil && m.canWatch(w) {
		current = w
	}
	currentRank := maxInt
	if current != nil {
		currentRank = m.priority(current)
	}
	found := newOrderedChannels()
	if current != nil {
		found.add(current)
	}
	var noACL []model.Game
	acl := newOrderedChannels()
	for _, c := range m.inventory {
		if !m.isWanted(c.Game) || !c.CanFinish() {
			continue
		}
		rank := gameIndex(m.wantedGames, &c.Game)
		if c.IsPinned() {
			rank = -1
		}
		if rank > currentRank {
			continue
		}
		if len(c.AllowedChannels) > 0 {
			for _, ch := range c.AllowedChannels {
				acl.add(ch)
			}
		} else if gameIndex(noACL, &c.Game) < 0 {
			noACL = append(noACL, c.Game)
		}
	}
	var aclChannels []*model.Channel
	for _, ch := range acl.order {
		if !found.has(ch) {
			aclChannels = append(aclChannels, ch)
		}
	}
	if err := m.bulkCheckOnline(ctx, aclChannels); err != nil {
		return err
	}
	for _, ch := range aclChannels {
		found.add(ch)
	}
	var failure error
	for _, g := range noACL {
		for _, dropsOnly := range m.searchFilters(g) {
			live, err := m.getLiveStreams(ctx, g, dropsOnly)
			if err != nil {
				if canceled(ctx) {
					return ctx.Err()
				}
				m.logf("Channels unavailable: %v", err)
				failure = err
				continue
			}
			for _, ch := range live {
				found.add(ch)
			}
		}
	}
	if failure != nil && !slices.ContainsFunc(found.order, (*model.Channel).Online) {
		return failure
	}
	clear(m.channels)
	m.channelList = nil

	var watchingID int64 = -1
	if current != nil {
		watchingID = current.ID
	}
	var groupOrder []gameKey
	groups := map[gameKey][]*model.Channel{}
	for _, ch := range found.order {
		if !ch.Online() && ch.ID != watchingID {
			continue
		}
		key := keyOf(ch.Game())
		if _, ok := groups[key]; !ok {
			groupOrder = append(groupOrder, key)
		}
		groups[key] = append(groups[key], ch)
	}
	var ordered []*model.Channel
	for _, key := range groupOrder {
		group := groups[key]
		slices.SortStableFunc(group, func(a, b *model.Channel) int {
			if c := compareDesc(a.ID == watchingID, b.ID == watchingID); c != 0 {
				return c
			}
			if c := compareDesc(a.ACLBased, b.ACLBased); c != 0 {
				return c
			}
			if c := compareDesc(a.DropsEnabled(), b.DropsEnabled()); c != 0 {
				return c
			}
			return viewersOr(b, -1) - viewersOr(a, -1)
		})
		ordered = append(ordered, group[:min(len(group), channelsPerGame)]...)
	}
	slices.SortStableFunc(ordered, func(a, b *model.Channel) int { return viewersOr(b, -1) - viewersOr(a, -1) })
	slices.SortStableFunc(ordered, func(a, b *model.Channel) int { return compareDesc(a.DropsEnabled(), b.DropsEnabled()) })
	slices.SortStableFunc(ordered, func(a, b *model.Channel) int { return compareDesc(a.ACLBased, b.ACLBased) })
	slices.SortStableFunc(ordered, func(a, b *model.Channel) int { return cmpInt(m.priority(a), m.priority(b)) })
	for _, ch := range found.order {
		if !slices.Contains(ordered, ch) {
			ch.Remove()
		}
	}
	for _, ch := range ordered {
		m.channels[ch.ID] = ch
		m.channelList = append(m.channelList, ch)
	}
	m.channelsFetchedAt = time.Now()
	if m.dropWatching() != nil && current == nil {
		m.stopDrop()
	}
	for _, ch := range m.channelList {
		if m.canWatch(ch) {
			m.displayFirstDrop(m.activeCampaign(ch), false)
			break
		}
	}
	return nil
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// searchFilters returns whether to search the game for channels with drops only. Rewards are earned on any channel,
// so a game with drops and a reward is searched both ways, channels with drops first.
func (m *Miner) searchFilters(g model.Game) []bool {
	var filters []bool
	for _, reward := range []bool{false, true} {
		if slices.ContainsFunc(m.inventory, func(c *model.Campaign) bool {
			return c.IsReward == reward && c.Game.ID == g.ID && len(c.AllowedChannels) == 0 && c.CanFinish()
		}) {
			filters = append(filters, !reward)
		}
	}
	return filters
}

type gameDirectoryData struct {
	Game *struct {
		Streams *struct {
			Edges []struct {
				Node *model.DirectoryStream `json:"node"`
			} `json:"edges"`
		} `json:"streams"`
	} `json:"game"`
}

func (m *Miner) getLiveStreams(ctx context.Context, g model.Game, dropsOnly bool) ([]*model.Channel, error) {
	filters := []string{}
	if dropsOnly {
		filters = []string{"DROPS_ENABLED"}
	}
	r, err := m.anonGQL1(ctx, twitch.GameDirectory.With(twitch.Vars{
		"limit": channelsPerGame,
		"slug":  g.Slug,
		"options": twitch.Vars{
			"includeRestricted": []string{"SUB_ONLY_LIVE"},
			"systemFilters":     filters,
		},
	}))
	if err == nil && r == nil {
		err = &twitch.GQLError{Message: "Empty response"}
	}
	if err != nil {
		if canceled(ctx) {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("game: %s: %w", g.Slug, err)
	}
	data, _ := twitch.Data[gameDirectoryData](r)
	var out []*model.Channel
	if data.Game == nil || data.Game.Streams == nil {
		return out, nil
	}
	for _, edge := range data.Game.Streams.Edges {
		if edge.Node == nil || edge.Node.Broadcaster == nil {
			continue
		}
		b := edge.Node.Broadcaster
		m.setAvatar(b.Login, b.ProfileImageURL)
		out = append(out, model.DirectoryChannel(*edge.Node, dropsOnly))
	}
	return out, nil
}

func (m *Miner) bulkCheckOnline(ctx context.Context, channels []*model.Channel) error {
	if len(channels) == 0 {
		return nil
	}
	ops := make([]twitch.Op, len(channels))
	for i, ch := range channels {
		ops[i] = streamOp(ch)
	}
	responses, err := m.anonGQL(ctx, ops...)
	if err != nil {
		return err
	}
	streams := streamUsers(channels, responses)
	var ids []int64
	for id, user := range streams {
		if user != nil && user.Stream != nil {
			ids = append(ids, id)
		}
	}
	availableDrops, err := m.lookUpDrops(ctx, ids)
	if err != nil {
		return err
	}
	m.applyStreams(channels, streams, availableDrops)
	return nil
}

// lookUpDrops returns the campaigns Twitch lists per channel, if only channels that list a drop are used.
func (m *Miner) lookUpDrops(ctx context.Context, ids []int64) (map[int64][]string, error) {
	if !m.Settings.AvailableDropsCheck || len(ids) == 0 {
		return nil, nil
	}
	ops := make([]twitch.Op, len(ids))
	for i, id := range ids {
		ops[i] = twitch.AvailableDrops.With(twitch.Vars{"channelID": idString(id)})
	}
	responses, err := m.anonGQL(ctx, ops...)
	if err != nil {
		return nil, err
	}
	return readAvailableDrops(responses), nil
}

// readAvailableDrops returns the campaigns per channel, leaving out channels Twitch failed to answer for.
func readAvailableDrops(responses []jsontext.Value) map[int64][]string {
	out := map[int64][]string{}
	for _, r := range responses {
		if data, ok := twitch.Data[availableDropsData](r); ok && data.Channel != nil {
			out[int64(data.Channel.ID)] = data.campaignIDs()
		}
	}
	return out
}

func (m *Miner) applyStreams(channels []*model.Channel, streams map[int64]*model.StreamUser, availableDrops map[int64][]string) {
	for _, ch := range channels {
		switch user, ok := streams[ch.ID]; {
		case !ok:
		case user == nil:
			ch.Stream = nil
		default:
			m.externalUpdate(ch, *user, availableDrops)
		}
	}
}

func (m *Miner) singleChannelLoop(ctx context.Context) error {
	for {
		if err := m.delayUntil(ctx, time.Now().Add(m.Intervals.SearchInterval())); err != nil {
			return err
		}
		if m.Settings.Paused {
			continue
		}
		if err := m.pollSingleChannels(ctx); err != nil {
			return err
		}
		added, err := m.addFollowedBadges(ctx)
		if err != nil {
			return err
		}
		if added {
			m.RefreshInventory()
		}
		changed, err := m.points.poll(ctx)
		switch {
		case canceled(ctx):
			return ctx.Err()
		case err != nil:
			m.logf("Channel points status check failed: %v", err)
		case changed:
			m.syncChannelTopics()
			m.requestSwitch()
		}
	}
}

// pollSingleChannels checks the channels of campaigns that only one channel can earn.
func (m *Miner) pollSingleChannels(ctx context.Context) error {
	var order []*model.Channel
	groups := map[int64][]*model.Channel{}
	for _, c := range m.inventory {
		if len(c.AllowedChannels) != 1 || !c.Active() || c.Finished() {
			continue
		}
		ch := c.AllowedChannels[0]
		if _, ok := groups[ch.ID]; !ok {
			order = append(order, ch)
		}
		groups[ch.ID] = append(groups[ch.ID], ch)
	}
	if len(order) == 0 {
		return nil
	}
	ops := make([]twitch.Op, len(order))
	for i, ch := range order {
		ops[i] = streamOp(ch)
	}
	responses, err := m.anonGQL(ctx, ops...)
	if err != nil {
		if canceled(ctx) {
			return ctx.Err()
		}
		m.logf("Channel status check failed: %v", err)
		return nil
	}
	users := streamUsers(order, responses)
	var unchecked []int64
	for id, user := range users {
		if user != nil && user.Stream != nil && slices.ContainsFunc(groups[id], func(ch *model.Channel) bool {
			return !keepsDrops(ch.Stream, m.newStream(*user))
		}) {
			unchecked = append(unchecked, id)
		}
	}
	availableDrops, err := m.lookUpDrops(ctx, unchecked)
	if err != nil {
		if canceled(ctx) {
			return ctx.Err()
		}
		m.logf("Available drops check failed: %v", err)
	}
	for id, user := range users {
		for _, ch := range groups[id] {
			m.applyStatus(ch, user, availableDrops)
		}
	}
	return nil
}

func channelTopicIDs(id int64) []string {
	return []string{pubsub.TopicID(pubsub.ChannelStreamState, id), pubsub.TopicID(pubsub.ChannelStreamUpdate, id)}
}

// syncChannelTopics subscribes to the stream topics of the watched and listed channels only.
func (m *Miner) syncChannelTopics() {
	pool, ctx := m.pool, m.ctx
	if pool == nil || ctx == nil {
		return
	}
	wanted := map[int64]bool{}
	for _, p := range m.points.channels {
		wanted[p.Channel.ID] = true
	}
	for _, w := range m.Watched() {
		wanted[w.Channel.ID] = true
	}
	var removed []string
	var added []pubsub.Topic
	for id := range m.topicChannels {
		if !wanted[id] {
			removed = append(removed, channelTopicIDs(id)...)
		}
	}
	for id := range wanted {
		if !m.topicChannels[id] {
			added = append(added,
				pubsub.NewTopic(pubsub.ChannelStreamState, id, m.handler(ctx, m.processStreamState)),
				pubsub.NewTopic(pubsub.ChannelStreamUpdate, id, m.handler(ctx, m.processStreamUpdate)))
		}
	}
	m.syncTopics(pool, removed, added)
	m.topicChannels = wanted

	// Raids only happen at the end of a live stream.
	raids := map[int64]bool{}
	for _, p := range m.points.channels {
		if p.Channel.Online() && m.Settings.PointsOptions(p.Channel.ID).Points {
			raids[p.Channel.ID] = true
		}
	}
	for _, c := range m.idlePoints.channels {
		if c.channel.Online() {
			raids[c.channel.ID] = true
		}
	}
	removed, added = nil, nil
	for id := range m.raidChannels {
		if !raids[id] {
			removed = append(removed, pubsub.TopicID(pubsub.ChannelRaid, id))
		}
	}
	for id := range raids {
		if !m.raidChannels[id] {
			added = append(added, pubsub.NewTopic(pubsub.ChannelRaid, id, m.handler(ctx, m.points.joinRaid)))
		}
	}
	m.syncTopics(pool, removed, added)
	m.raidChannels = raids
}

func (m *Miner) syncTopics(pool *pubsub.Pool, removed []string, added []pubsub.Topic) {
	if len(removed) > 0 {
		if err := pool.RemoveTopics(removed...); err != nil {
			m.logf("Websocket topics not removed: %v", err)
		}
	}
	if len(added) > 0 {
		if err := pool.AddTopics(added...); err != nil {
			m.logf("Websocket topics not added: %v", err)
		}
	}
}

func (m *Miner) trackedChannels(channelID int64) []*model.Channel {
	var out []*model.Channel
	if ch, ok := m.channels[channelID]; ok {
		out = append(out, ch)
	}
	if p := m.points.get(channelID); p != nil {
		out = append(out, p.Channel)
	}
	if b := m.idle.badge; b != nil && b.channel.ID == channelID {
		out = append(out, b.channel)
	}
	if ch := m.idlePointsChannel(channelID); ch != nil {
		out = append(out, ch)
	}
	return out
}

type streamStateMessage struct {
	Type    string     `json:"type"`
	Viewers twitch.Int `json:"viewers"`
}

func (m *Miner) processStreamState(_ context.Context, channelID int64, message jsontext.Value) error {
	msg, ok := decode[streamStateMessage](message)
	if !ok {
		return nil
	}
	for _, ch := range m.trackedChannels(channelID) {
		switch msg.Type {
		case "viewcount":
			if !ch.Online() {
				m.checkOnline(ch)
			} else {
				ch.Stream.Viewers = int(msg.Viewers)
			}
		case "stream-down":
			m.setOffline(ch)
		case "stream-up":
			m.checkOnline(ch)
		}
	}
	return nil
}

func (m *Miner) processStreamUpdate(_ context.Context, channelID int64, _ jsontext.Value) error {
	for _, ch := range m.trackedChannels(channelID) {
		m.logf("Channel update from websocket: %s", ch.Name())
		m.checkOnline(ch)
	}
	return nil
}

func (m *Miner) onChannelUpdate(ch *model.Channel, before, after *model.LiveStream) {
	watched := slices.ContainsFunc(m.Watched(), func(w Watched) bool { return w.Channel == ch })
	if p := m.points.owner(ch); p != nil {
		p.updateStreak()
		if (before == nil) != (after == nil) {
			if after == nil {
				m.logf("%s goes OFFLINE", ch.Name())
			} else {
				m.logf("%s goes ONLINE", ch.Name())
				m.checkPointsBadge(ch)
			}
			m.syncChannelTopics()
			m.requestSwitch()
		} else if watched && after == nil {
			m.requestSwitch()
		}
		return
	}
	if m.idlePointsChannel(ch.ID) == ch {
		if after == nil {
			m.logf("%s goes OFFLINE", ch.Name())
			m.requestSwitch()
		}
		return
	}
	switch {
	case before == nil:
		if after == nil {
			return
		}
		if m.shouldSwitch(ch) {
			m.printf("%s goes ONLINE, switching...", ch.Name())
			m.requestSwitch()
		} else {
			m.logf("%s goes ONLINE", ch.Name())
		}
	case ch == m.dropChannel && m.dropReason == ReasonBadge:
		if after == nil {
			m.printf("%s goes OFFLINE, switching...", ch.Name())
			m.requestSwitch()
		}
	case ch == m.dropWatching():
		if !m.canWatch(ch) {
			if after == nil {
				m.printf("%s goes OFFLINE, switching...", ch.Name())
			} else {
				m.logf("%s status has been updated, switching...", ch.Name())
			}
			m.requestRegather()
		}
	case after != nil && m.shouldSwitch(ch):
		m.requestSwitch()
	}
}
