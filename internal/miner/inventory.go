package miner

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/twitch"
)

type inventoryResponse struct {
	CurrentUser *struct {
		Inventory *struct {
			GameEventDrops []struct {
				ID            string `json:"id"`
				LastAwardedAt string `json:"lastAwardedAt"`
			} `json:"gameEventDrops"`
			InProgress []model.CampaignData `json:"dropCampaignsInProgress"`
		} `json:"inventory"`
	} `json:"currentUser"`
}

type campaignsResponse struct {
	CurrentUser *struct {
		DropCampaigns []model.CampaignData `json:"dropCampaigns"`
	} `json:"currentUser"`
}

type campaignDetailsResponse struct {
	User *struct {
		DropCampaign *model.CampaignData `json:"dropCampaign"`
	} `json:"user"`
}

func (m *Miner) fetchInventory(ctx context.Context) error {
	m.status = "Fetching inventory..."
	data, err := m.gql1(ctx, twitch.Inventory)
	if err != nil {
		return err
	}
	inv, _ := twitch.Decode[inventoryResponse](data)
	if inv.CurrentUser == nil || inv.CurrentUser.Inventory == nil {
		return errors.New("Twitch returned no inventory")
	}
	claimedBenefits := map[string]time.Time{}
	for _, b := range inv.CurrentUser.Inventory.GameEventDrops {
		if at, err := time.Parse(time.RFC3339, b.LastAwardedAt); err == nil {
			claimedBenefits[b.ID] = at
		}
	}
	inProgress := inv.CurrentUser.Inventory.InProgress

	data, err = m.gql1(ctx, twitch.Campaigns)
	if err != nil {
		return err
	}
	list, _ := twitch.Decode[campaignsResponse](data)
	if list.CurrentUser == nil || list.CurrentUser.DropCampaigns == nil {
		return errors.New("Twitch returned no campaign list")
	}
	var available []model.CampaignData
	availableByID := map[string]model.CampaignData{}
	for _, c := range list.CurrentUser.DropCampaigns {
		if c.Status != "ACTIVE" && c.Status != "UPCOMING" {
			continue
		}
		if _, dup := availableByID[c.ID]; !dup {
			available = append(available, c)
		}
		availableByID[c.ID] = c
	}

	m.status = "Fetching campaigns..."
	cache := m.cache
	var snapshot cacheSnapshot
	_ = m.unlocked(ctx, func() error { snapshot = cache.read(); return nil })
	if err := ctx.Err(); err != nil {
		return err
	}
	details := map[string]model.CampaignData{}
	var missing []string
	for _, c := range available {
		if cached, ok := snapshot.get(c.ID, availableByID[c.ID].Fingerprint(), false); ok {
			details[c.ID] = cached
		} else {
			missing = append(missing, c.ID)
		}
	}
	fetched, err := m.fetchCampaignDetails(ctx, missing)
	if err != nil {
		return err
	}
	toCache := map[string]fetchedDetails{}
	for id, d := range fetched {
		listing, ok := availableByID[id]
		if !ok {
			continue
		}
		details[id] = d
		toCache[id] = fetchedDetails{fingerprint: listing.Fingerprint(), details: d}
	}
	for _, id := range missing {
		if _, ok := details[id]; ok {
			continue
		}
		if stale, ok := snapshot.get(id, availableByID[id].Fingerprint(), true); ok {
			details[id] = stale
		}
	}
	if len(available) > 0 && len(details) == 0 {
		return errors.New("Twitch returned no campaign details")
	}
	listedIDs := make([]string, len(available))
	for i, c := range available {
		listedIDs[i] = c.ID
	}
	_ = m.unlocked(ctx, func() error { cache.update(listedIDs, toCache); return nil })
	if err := ctx.Err(); err != nil {
		return err
	}
	m.logf("Campaign details: %d cached, %d fetched", len(available)-len(missing), len(missing))

	// The listed campaigns come first, then the ones in progress, which win over the listings.
	progressByID := map[string]model.CampaignData{}
	var progressOrder []string
	for _, c := range inProgress {
		if _, dup := progressByID[c.ID]; !dup {
			progressOrder = append(progressOrder, c.ID)
		}
		progressByID[c.ID] = c
	}
	merged := map[string]model.CampaignData{}
	var order []string
	for _, c := range available {
		listing := c
		if d, ok := details[c.ID]; ok {
			listing = model.Merge(c, d)
		}
		merged[c.ID] = listing
		if _, ok := progressByID[c.ID]; !ok {
			order = append(order, c.ID)
		}
	}
	for _, id := range progressOrder {
		if listing, ok := merged[id]; ok {
			merged[id] = model.Merge(progressByID[id], listing)
		} else {
			merged[id] = progressByID[id]
		}
		order = append(order, id)
	}

	var campaigns []*model.Campaign
	for _, id := range order {
		data := merged[id]
		if data.Game == nil {
			continue
		}
		c, err := model.NewCampaign(m.Settings, data, claimedBenefits)
		if err != nil {
			m.logf("Skipping malformed campaign %s: %v", id, err)
			continue
		}
		campaigns = append(campaigns, c)
	}
	rewards, err := m.fetchRewardCampaigns(ctx)
	if err != nil {
		return err
	}
	campaigns = append(campaigns, rewards...)
	if err := m.fetchFollowed(ctx); err != nil {
		return err
	}
	if _, err := m.addFollowedBadges(ctx); err != nil {
		return err
	}
	badges, err := m.fetchChannelBadges(ctx)
	if err != nil {
		return err
	}
	campaigns = append(campaigns, badges...)
	slices.SortStableFunc(campaigns, func(a, b *model.Campaign) int { return compareDesc(a.Active(), b.Active()) })
	sortTime := func(c *model.Campaign) time.Time {
		if c.Upcoming() {
			return c.StartsAt
		}
		return c.EndsAt
	}
	slices.SortStableFunc(campaigns, func(a, b *model.Campaign) int { return sortTime(a).Compare(sortTime(b)) })
	slices.SortStableFunc(campaigns, func(a, b *model.Campaign) int { return compareDesc(a.Eligible(), b.Eligible()) })

	unclaimedBefore := map[string]bool{}
	for id, d := range m.drops {
		if !d.IsClaimed {
			unclaimedBefore[id] = true
		}
	}
	clear(m.drops)
	clear(m.campaigns)
	m.maintenanceTriggers = nil
	triggers := map[time.Time]bool{}
	// Starts and ends before the next regular update get their own update.
	nextUpdate := time.Now().Add(m.Intervals.CampaignUpdateInterval())
	for _, c := range campaigns {
		for _, d := range c.Drops {
			m.drops[d.ID] = d
		}
		if c.CanEarnWithin(nextUpdate) {
			for _, t := range c.TimeTriggers() {
				triggers[t.UTC()] = true
			}
		}
		m.campaigns[c.ID] = c
	}
	m.inventory = campaigns
	m.lastUpdated = time.Now()
	for _, c := range campaigns {
		for _, d := range c.Drops {
			if d.IsClaimed && (unclaimedBefore[d.ID] || awardedSince(d, claimedBenefits, m.startedAt)) {
				m.onDropClaimed(d)
			}
		}
	}
	if _, err := m.pollRewardProgress(ctx, nil); err != nil {
		return err
	}
	if err := m.pollBadgeChannels(ctx); err != nil {
		return err
	}
	if err := m.loadPointsChannels(ctx); err != nil {
		return err
	}
	m.inventoryChanged()
	if err := m.pollSingleChannels(ctx); err != nil {
		return err
	}

	for _, d := range m.drops {
		if d.RewardStatus == model.RewardWaiting && d.NextRepeatAt.Before(nextUpdate) {
			triggers[d.NextRepeatAt.UTC()] = true
		}
	}
	now := time.Now()
	for t := range triggers {
		if t.After(now) {
			m.maintenanceTriggers = append(m.maintenanceTriggers, t)
		}
	}
	slices.SortFunc(m.maintenanceTriggers, time.Time.Compare)
	if m.maintCancel != nil {
		m.maintCancel()
	}
	maintCtx, cancel := context.WithCancel(ctx)
	m.maintCancel = cancel
	m.goCritical(maintCtx, m.maintenance)
	return nil
}

func awardedSince(d *model.Drop, claimed map[string]time.Time, since time.Time) bool {
	return slices.ContainsFunc(d.Benefits, func(b model.Benefit) bool {
		at, ok := claimed[b.ID]
		return ok && !at.Before(since) && !d.StartsAt.After(at) && at.Before(d.EndsAt)
	})
}

// fetchCampaignDetails fetches the details of the campaigns, 20 per request and the requests in parallel.
func (m *Miner) fetchCampaignDetails(ctx context.Context, ids []string) (map[string]model.CampaignData, error) {
	out := map[string]model.CampaignData{}
	if len(ids) == 0 {
		return out, nil
	}
	userLogin := idString(m.tw.Auth.UserID())
	parts := chunks(ids, 20)
	results := make([]map[string]model.CampaignData, len(parts))
	tw := m.tw
	err := m.unlocked(ctx, func() error {
		return fanOut(ctx, len(parts), func(ctx context.Context, i int) error {
			ops := make([]twitch.Op, len(parts[i]))
			for j, id := range parts[i] {
				ops[j] = twitch.CampaignDetails.With(twitch.Vars{"channelLogin": userLogin, "dropID": id})
			}
			responses, err := tw.GQL(ctx, ops...)
			if err != nil {
				if isGQLError(err) {
					m.log.Debug("Campaign details unavailable: " + err.Error())
					return nil
				}
				return err
			}
			found := map[string]model.CampaignData{}
			for _, r := range responses {
				if d, ok := twitch.Decode[campaignDetailsResponse](r); ok && d.User != nil && d.User.DropCampaign != nil {
					found[d.User.DropCampaign.ID] = *d.User.DropCampaign
				}
			}
			results[i] = found
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	for _, r := range results {
		maps.Copy(out, r)
	}
	return out, nil
}

func (m *Miner) fetchRewardCampaigns(ctx context.Context) ([]*model.Campaign, error) {
	data, err := m.gql1(ctx, twitch.RewardCampaigns)
	if err != nil {
		if isGQLError(err) {
			m.logf("Reward campaigns unavailable: %v", err)
			return m.previousRewards(), nil
		}
		return nil, err
	}
	return m.readRewardCampaigns(data), nil
}

// readRewardCampaigns returns the sitewide rewards, or the known ones if Twitch left them out because of an error.
func (m *Miner) readRewardCampaigns(data jsontext.Value) []*model.Campaign {
	r, _ := twitch.Decode[struct {
		Rewards []model.RewardCampaign `json:"rewardCampaignsAvailableToUser"`
	}](data)
	if r.Rewards == nil {
		m.logf("Twitch didn't return the reward campaigns")
		return m.previousRewards()
	}
	var out []*model.Campaign
	for _, reward := range r.Rewards {
		cd, ok := model.SitewideRewardCampaign(reward)
		if !ok {
			continue
		}
		c, err := model.NewCampaign(m.Settings, cd, map[string]time.Time{})
		if err != nil {
			m.logf("Skipping malformed reward campaign %s: %v", reward.ID, err)
			continue
		}
		out = append(out, c)
	}
	return out
}

// previousRewards returns the known sitewide rewards.
func (m *Miner) previousRewards() []*model.Campaign {
	var out []*model.Campaign
	for _, c := range m.inventory {
		if c.IsReward && !c.IsChannelBadge {
			out = append(out, c)
		}
	}
	return out
}

// pollRewardProgress applies the reward progress, on the channel if given. It returns true if the channel can no
// longer be watched for the reward it was watched for.
func (m *Miner) pollRewardProgress(ctx context.Context, ch *model.Channel) (bool, error) {
	if !slices.ContainsFunc(m.inventory, func(c *model.Campaign) bool { return c.IsReward }) {
		return false, nil
	}
	var channelID int64
	if ch != nil {
		channelID = ch.ID
	} else {
		i := slices.IndexFunc(m.inventory, func(c *model.Campaign) bool { return c.IsReward && !c.IsChannelBadge })
		if i < 0 {
			return false, nil
		}
		live, err := m.getLiveStreams(ctx, m.inventory[i].Game, false)
		switch {
		case canceled(ctx):
			return false, ctx.Err()
		case err != nil:
			m.logf("Reward progress unavailable: %v", err)
		case len(live) > 0:
			channelID = live[0].ID
		}
		if channelID == 0 {
			return false, nil
		}
	}
	m.lastRewardPoll = time.Now()
	m.lastRewardPollChan = channelID
	watchedBefore := false
	if ch != nil {
		if c := m.activeCampaign(ch); c != nil && c.IsReward {
			watchedBefore = true
		}
	}
	applied, err := m.applyChannelProgress(ctx, channelID, ch)
	if err != nil || !applied {
		return false, err
	}
	return watchedBefore && !m.canWatch(ch), nil
}

// uncountedPick reports whether Twitch has the reward in progress without counting it, as with a reward the viewer
// has to choose on Twitch first. Twitch only starts the progress window with the first minute it counts.
func uncountedPick(auto bool, p *model.RewardProgress) bool {
	return !auto && p != nil && p.Status != nil && *p.Status == "IN_PROGRESS" &&
		p.CurrentWindow == nil && p.CurrentMinutesWatched == 0
}

// checkUncounted sets a reward aside until the next campaign update once Twitch hasn't counted it for a while.
func (m *Miner) checkUncounted(d *model.Drop, uncounted, watched bool) {
	now := time.Now()
	if !uncounted {
		delete(m.uncountedSince, d.ID)
		delete(m.setAside, d.ID)
		return
	}
	if until, ok := m.setAside[d.ID]; ok {
		if now.Before(until) {
			d.RewardStatus = model.RewardLocked
			return
		}
		delete(m.setAside, d.ID)
	}
	if d.RewardStatus != model.RewardInProgress || !watched {
		delete(m.uncountedSince, d.ID)
		return
	}
	since, ok := m.uncountedSince[d.ID]
	if !ok {
		m.uncountedSince[d.ID] = now
		return
	}
	if now.Sub(since) < uncountedLimit {
		return
	}
	delete(m.uncountedSince, d.ID)
	m.setAside[d.ID] = now.Add(m.Intervals.CampaignUpdateInterval())
	d.RewardStatus = model.RewardLocked
	m.printf("Twitch isn't counting %s (%s), choose it on a Twitch channel first", d.RewardsText(), d.Campaign.Name)
}

func (m *Miner) pollBadgeChannels(ctx context.Context) error {
	var ids []int64
	for _, c := range m.inventory {
		if c.IsChannelBadge && len(c.AllowedChannels) > 0 && !slices.Contains(ids, c.AllowedChannels[0].ID) {
			ids = append(ids, c.AllowedChannels[0].ID)
		}
	}
	for _, id := range ids {
		if _, err := m.applyChannelProgress(ctx, id, nil); err != nil {
			return err
		}
	}
	return nil
}

type channelProgressResponse struct {
	Campaigns []struct {
		ID           string                `json:"id"`
		RewardGroups []rewardGroupProgress `json:"rewardGroups"`
	} `json:"channelDropCampaignsProgress"`
}

type rewardGroupProgress struct {
	ID               string `json:"id"`
	ProgressCriteria *struct {
		IsAutoProgressable *bool `json:"isAutoProgressable"`
		RepeatableConfig   *struct {
			RepeatableTimes twitch.Int `json:"repeatableTimes"`
		} `json:"repeatableConfig"`
	} `json:"progressCriteria"`
	Self *model.RewardProgress `json:"self"`
}

func (g rewardGroupProgress) autoProgressable() bool {
	pc := g.ProgressCriteria
	return pc == nil || pc.IsAutoProgressable == nil || *pc.IsAutoProgressable
}

// repeats is how many times, once per day, the minutes have to be watched; 0 if they aren't repeated.
func (g rewardGroupProgress) repeats() int {
	if pc := g.ProgressCriteria; pc != nil && pc.RepeatableConfig != nil {
		return int(pc.RepeatableConfig.RepeatableTimes)
	}
	return 0
}

func (m *Miner) channelProgress(ctx context.Context, channelID int64) (channelProgressResponse, error) {
	data, err := m.gql1(ctx, twitch.ChannelCampaignsProgress.With(twitch.Vars{"channelID": idString(channelID)}))
	if err != nil {
		return channelProgressResponse{}, err
	}
	r, _ := twitch.Decode[channelProgressResponse](data)
	return r, nil
}

// applyChannelProgress applies the reward progress on the channel. watched is the channel being watched, if any.
func (m *Miner) applyChannelProgress(ctx context.Context, channelID int64, watched *model.Channel) (bool, error) {
	r, err := m.channelProgress(ctx, channelID)
	if err != nil {
		if isGQLError(err) {
			m.logf("Reward progress unavailable: %v", err)
			return false, nil
		}
		return false, err
	}
	for _, data := range r.Campaigns {
		c, ok := m.campaigns[data.ID]
		if !ok || !c.IsReward {
			continue
		}
		for _, group := range data.RewardGroups {
			d := c.Drop(group.ID)
			if d == nil {
				continue
			}
			d.ApplyRewardProgress(group.Self, group.repeats())
			if !c.IsChannelBadge {
				m.checkUncounted(d, uncountedPick(group.autoProgressable(), group.Self), watched != nil && m.activeCampaign(watched) == c)
			}
			m.noteRewardClaim(d)
		}
	}
	m.removeEarnedBadgeChannels()
	return true, nil
}

// noteRewardClaim reports a reward as claimed when it turns claimed after it was seen unfinished.
func (m *Miner) noteRewardClaim(d *model.Drop) {
	if !d.IsClaimed {
		m.unclaimedRewards[d.ID] = true
	} else if m.unclaimedRewards[d.ID] {
		delete(m.unclaimedRewards, d.ID)
		m.onDropClaimed(d)
	}
}

func (m *Miner) removeEarnedBadgeChannels() {
	for _, entry := range slices.Clone(m.Settings.BadgeChannels) {
		var campaigns []*model.Campaign
		for _, c := range m.inventory {
			if c.IsChannelBadge && len(c.AllowedChannels) > 0 && c.AllowedChannels[0].ID == entry.ID {
				campaigns = append(campaigns, c)
			}
		}
		earned := len(campaigns) > 0 && !slices.ContainsFunc(campaigns, func(c *model.Campaign) bool {
			return slices.ContainsFunc(c.Drops, func(d *model.Drop) bool { return !d.IsClaimed })
		})
		if !earned {
			continue
		}
		m.Settings.BadgeChannels = slices.DeleteFunc(m.Settings.BadgeChannels, func(e settings.ChannelEntry) bool { return e.ID == entry.ID })
		m.printf("Channel badge earned on %s, removing the channel from the list", campaigns[0].AllowedChannels[0].Name())
		m.channelsChanged()
	}
}

// Twitch rejects lookups of more channels.
const maxOwnedChannels = 50

type ownedCampaignsResponse struct {
	Owned []struct {
		Channel *struct {
			ID twitch.Int `json:"id"`
		} `json:"channel"`
		Campaigns []model.OwnedCampaign `json:"campaigns"`
	} `json:"channelOwnedDropCampaigns"`
}

func (m *Miner) fetchOwnedCampaigns(ctx context.Context, channelIDs []string) (ownedCampaignsResponse, error) {
	parts := chunks(channelIDs, maxOwnedChannels)
	ops := make([]twitch.Op, len(parts))
	for i, part := range parts {
		ops[i] = twitch.ChannelOwnedCampaigns.With(twitch.Vars{"channelIDs": part})
	}
	responses, err := m.anonGQL(ctx, ops...)
	if err != nil {
		return ownedCampaignsResponse{}, err
	}
	return readOwnedCampaigns(responses)
}

// readOwnedCampaigns merges the responses. It fails if Twitch reported an error instead of the campaigns in one of them.
func readOwnedCampaigns(responses []jsontext.Value) (ownedCampaignsResponse, error) {
	var out ownedCampaignsResponse
	for _, response := range responses {
		var r struct {
			Data   *ownedCampaignsResponse `json:"data"`
			Errors []jsontext.Value        `json:"errors"`
		}
		if json.Unmarshal(response, &r) != nil || r.Data == nil || len(r.Errors) > 0 && r.Data.Owned == nil {
			return ownedCampaignsResponse{}, &twitch.GQLError{Message: "Twitch didn't return the channel badges"}
		}
		out.Owned = append(out.Owned, r.Data.Owned...)
	}
	return out, nil
}

// CheckLiveBadges checks the given live points channels for watch badges, also seen ones. Call it within Do.
func (m *Miner) CheckLiveBadges(ids []int64) {
	for _, id := range ids {
		m.Settings.ForgetSeenBadges(id)
	}
	for _, p := range m.points.channels {
		if p.Channel.Online() && slices.Contains(ids, p.Channel.ID) {
			m.checkPointsBadge(p.Channel)
		}
	}
}

// checkPointsBadge adds a points channel to the channel badges if it has a new watch badge that isn't earned yet.
func (m *Miner) checkPointsBadge(ch *model.Channel) {
	if !m.wantsBadgeCheck(ch) || m.badgeChecks[ch.ID] || m.ctx == nil {
		return
	}
	m.badgeChecks[ch.ID] = true
	m.goRun(m.ctx, func(ctx context.Context) error {
		defer delete(m.badgeChecks, ch.ID)
		user := model.UserData{ID: twitch.Int(ch.ID), Login: ch.Login, DisplayName: ch.Name(), ProfileImageURL: m.avatars[ch.Login]}
		owned, err := m.fetchOwnedCampaigns(ctx, []string{idString(ch.ID)})
		added := false
		if err == nil {
			added, err = m.addNewBadges(ctx, []model.UserData{user}, owned, func(int64) bool { return m.wantsBadgeCheck(ch) })
		}
		if err != nil {
			if !canceled(ctx) {
				m.logf("Badge check failed for %s: %v", ch.Login, err)
			}
			return nil
		}
		if added {
			m.RefreshInventory()
		}
		return nil
	})
}

func (m *Miner) wantsBadgeCheck(ch *model.Channel) bool {
	return !m.Settings.Paused && m.Settings.PointsOptions(ch.ID).Badge && !m.isBadgeChannel(ch.ID)
}

func (m *Miner) isBadgeChannel(id int64) bool {
	return slices.ContainsFunc(m.Settings.BadgeChannels, func(e settings.ChannelEntry) bool { return e.ID == id })
}

// addNewBadges adds the channels with a new watch badge that isn't earned yet to the channel badges, as long as
// wanted is true for them. It returns true if any was added.
func (m *Miner) addNewBadges(
	ctx context.Context, users []model.UserData, owned ownedCampaignsResponse, wanted func(id int64) bool,
) (bool, error) {
	added := false
	for _, o := range owned.Owned {
		if o.Channel == nil {
			continue
		}
		id := int64(o.Channel.ID)
		i := slices.IndexFunc(users, func(u model.UserData) bool { return int64(u.ID) == id })
		if i < 0 || !wanted(id) {
			continue
		}
		badges := m.newBadges(users[i], o.Campaigns)
		if len(badges) == 0 {
			continue
		}
		progress, err := m.channelProgress(ctx, id)
		if err != nil {
			return added, err
		}
		if wanted(id) && m.takeBadges(users[i], badges, progress) {
			added = true
		}
	}
	return added, nil
}

// newBadges returns the active watch badges that weren't seen yet.
func (m *Miner) newBadges(user model.UserData, campaigns []model.OwnedCampaign) []model.CampaignData {
	var badges []model.CampaignData
	for _, c := range campaigns {
		if data, ok := model.ChannelBadgeCampaign(c, user); ok && c.Status == "ACTIVE" && !m.Settings.HasSeenBadge(c.ID) {
			badges = append(badges, data)
		}
	}
	return badges
}

// takeBadges marks the badges as seen and adds their channel to the channel badges if one isn't earned yet.
func (m *Miner) takeBadges(user model.UserData, badges []model.CampaignData, progress channelProgressResponse) bool {
	seen := false
	for _, b := range badges {
		seen = m.seeBadge(b, int64(user.ID)) || seen
	}
	if !seen {
		return false
	}
	added := hasUnearned(badges, progress)
	if added {
		entry := m.Entry(user)
		m.Settings.BadgeChannels = append(m.Settings.BadgeChannels, entry)
		m.printf("%s has a channel badge, adding it to the channel badges", entry.Name)
	}
	m.channelsChanged()
	return added
}

func hasUnearned(badges []model.CampaignData, progress channelProgressResponse) bool {
	earned := map[string]bool{}
	for _, c := range progress.Campaigns {
		for _, g := range c.RewardGroups {
			if g.Self != nil && g.Self.Status != nil && (*g.Self.Status == "CLAIMED" || *g.Self.Status == "FULFILLED") {
				earned[g.ID] = true
			}
		}
	}
	return slices.ContainsFunc(badges, func(b model.CampaignData) bool {
		return slices.ContainsFunc(b.TimeBasedDrops, func(d model.DropData) bool { return !earned[d.ID] })
	})
}

// seeBadge keeps the badge from adding its channel to the channel badges again. It returns true if it was new.
func (m *Miner) seeBadge(badge model.CampaignData, channelID int64) bool {
	endsAt, _ := time.Parse(time.RFC3339, badge.EndAt)
	return m.Settings.AddSeenBadge(settings.SeenBadge{CampaignID: badge.ID, ChannelID: channelID, EndsAt: endsAt})
}

// fetchFollowed updates the followed channels if their badges are wanted. The known ones are kept if it fails.
func (m *Miner) fetchFollowed(ctx context.Context) error {
	if !m.Settings.FollowedBadges {
		m.followed = nil
		return nil
	}
	tw := m.tw
	var followed []model.UserData
	err := m.unlocked(ctx, func() (err error) {
		followed, err = fetchFollows(ctx, tw)
		return err
	})
	if canceled(ctx) {
		return ctx.Err()
	}
	if err != nil {
		m.printf("Followed channels unavailable: %v", err)
		return nil
	}
	m.followed = followed
	return nil
}

// addFollowedBadges adds the followed channels with a new watch badge to the channel badges and returns true if any
// was added. Twitch lists the badges of live channels only.
func (m *Miner) addFollowedBadges(ctx context.Context) (bool, error) {
	wanted := func(id int64) bool { return m.Settings.FollowedBadges && !m.isBadgeChannel(id) }
	var ids []string
	for _, u := range m.followed {
		if wanted(int64(u.ID)) {
			ids = append(ids, idString(int64(u.ID)))
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	followed := m.followed
	owned, err := m.fetchOwnedCampaigns(ctx, ids)
	added := false
	if err == nil {
		added, err = m.addNewBadges(ctx, followed, owned, wanted)
	}
	if canceled(ctx) {
		return added, ctx.Err()
	}
	if err != nil {
		m.logf("Followed channel badges unavailable: %v", err)
	}
	return added, nil
}

func (m *Miner) fetchChannelBadges(ctx context.Context) ([]*model.Campaign, error) {
	entries := slices.Clone(m.Settings.BadgeChannels)
	if len(entries) == 0 {
		m.unknownBadges = map[int64]bool{}
		m.checkedBadges = map[int64]bool{}
		m.subBadges = map[int64]time.Time{}
		m.Settings.DropEndedBadges(time.Now())
		return nil, nil
	}
	campaigns, err := m.channelBadges(ctx, entries)
	if err != nil {
		if canceled(ctx) {
			return nil, ctx.Err()
		}
		m.logf("%v", err)
		m.printf("Channel badges unavailable: %v", err)
		return m.previousBadges(), nil
	}
	m.removeEndedBadgeChannels(time.Now())
	return campaigns, nil
}

// previousBadges returns the known badges of the channels still listed.
func (m *Miner) previousBadges() []*model.Campaign {
	var out []*model.Campaign
	for _, c := range m.inventory {
		if c.IsChannelBadge && slices.ContainsFunc(m.Settings.BadgeChannels, func(e settings.ChannelEntry) bool {
			return slices.ContainsFunc(c.AllowedChannels, func(ch *model.Channel) bool { return ch.ID == e.ID })
		}) {
			out = append(out, c)
		}
	}
	return out
}

// removeEndedBadgeChannels removes the channels whose seen badges all ended. Channels without a seen badge stay.
func (m *Miner) removeEndedBadgeChannels(now time.Time) {
	for _, entry := range slices.Clone(m.Settings.BadgeChannels) {
		if end, ok := m.Settings.BadgeEnd(entry.ID); !ok || !end.Before(now) {
			continue
		}
		m.Settings.BadgeChannels = slices.DeleteFunc(m.Settings.BadgeChannels, func(e settings.ChannelEntry) bool { return e.ID == entry.ID })
		m.printf("The channel badge of %s has ended, removing the channel from the list", cmp.Or(entry.Name, entry.Login))
		m.channelsChanged()
	}
	m.Settings.DropEndedBadges(now)
}

func (m *Miner) channelBadges(ctx context.Context, entries []settings.ChannelEntry) ([]*model.Campaign, error) {
	ids := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	found, err := m.lookUpUsers(ctx, ids)
	if err != nil {
		return nil, err
	}
	users := map[int64]model.UserData{}
	var userIDs []string
	for _, u := range found {
		if _, ok := users[int64(u.ID)]; !ok {
			users[int64(u.ID)] = u
			userIDs = append(userIDs, idString(int64(u.ID)))
		}
	}
	m.unknownBadges = map[int64]bool{}
	m.checkedBadges = map[int64]bool{}
	m.subBadges = map[int64]time.Time{}
	for _, id := range ids {
		m.checkedBadges[id] = true
		if _, ok := users[id]; !ok {
			m.unknownBadges[id] = true
		}
	}
	changed := false
	for i := range m.Settings.BadgeChannels {
		entry := &m.Settings.BadgeChannels[i]
		if user, ok := users[entry.ID]; ok && m.updateEntry(entry, user) {
			changed = true
		}
	}
	if changed {
		m.channelsChanged()
	}
	if len(users) == 0 {
		return nil, nil
	}
	owned, err := m.fetchOwnedCampaigns(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	return m.ownedBadges(owned, users)
}

// ownedBadges returns the watch badges of the users and notes which users have a badge for subscribers.
func (m *Miner) ownedBadges(owned ownedCampaignsResponse, users map[int64]model.UserData) ([]*model.Campaign, error) {
	seen := false
	var campaigns []*model.Campaign
	for _, o := range owned.Owned {
		if o.Channel == nil {
			continue
		}
		user, ok := users[int64(o.Channel.ID)]
		if !ok {
			continue
		}
		for _, oc := range o.Campaigns {
			if end, ok := model.SubBadgeEnd(oc); ok {
				m.subBadges[int64(user.ID)] = end
			}
			data, ok := model.ChannelBadgeCampaign(oc, user)
			if !ok {
				continue
			}
			c, err := model.NewCampaign(m.Settings, data, map[string]time.Time{})
			if err != nil {
				return nil, err
			}
			campaigns = append(campaigns, c)
			seen = m.seeBadge(data, int64(user.ID)) || seen
		}
	}
	if seen {
		m.channelsChanged()
	}
	return campaigns, nil
}

type claimResponse struct {
	Errors []any `json:"errors"`
	Claim  *struct {
		Status string `json:"status"`
	} `json:"claimDropRewards"`
}

// claimDrop claims the drop and returns true if it is claimed.
func (m *Miner) claimDrop(ctx context.Context, d *model.Drop) (bool, error) {
	claimed, err := m.claimDropCore(ctx, d)
	if err != nil {
		return false, err
	}
	if !claimed {
		m.logf("Drop claim has potentially failed! Drop ID: %s", d.ID)
		return false, nil
	}
	d.MarkClaimed()
	m.onDropClaimed(d)
	return true, nil
}

func (m *Miner) claimDropCore(ctx context.Context, d *model.Drop) (bool, error) {
	if d.IsClaimed {
		return true, nil
	}
	if !d.CanClaim() {
		return false, nil
	}
	data, err := m.gql1(ctx, twitch.ClaimDrop.With(twitch.Vars{"input": twitch.Vars{"dropInstanceID": d.ClaimID}}))
	if err != nil {
		if isGQLError(err) {
			return false, nil
		}
		return false, err
	}
	r, _ := twitch.Decode[claimResponse](data)
	if len(r.Errors) > 0 || r.Claim == nil {
		return false, nil
	}
	return r.Claim.Status == "ELIGIBLE_FOR_ALL" || r.Claim.Status == "DROP_INSTANCE_ALREADY_CLAIMED", nil
}

func (m *Miner) loadPointsChannels(ctx context.Context) error {
	if err := m.points.load(ctx); err != nil {
		if canceled(ctx) {
			return ctx.Err()
		}
		m.logf("%v", err)
		m.printf("Channel points unavailable: %v", err)
		return nil
	}
	m.syncChannelTopics()
	return nil
}

// fetchOwnAvatar looks up the avatar of the account, retried at each inventory fetch until it worked once per run.
func (m *Miner) fetchOwnAvatar(ctx context.Context) error {
	userID := m.tw.Auth.UserID()
	if m.ownAvatarFetched || userID <= 0 {
		return nil
	}
	r, err := m.anonGQL1(ctx, twitch.UsersByID.With(twitch.Vars{"ids": []string{idString(userID)}}))
	if err != nil {
		if canceled(ctx) {
			return ctx.Err()
		}
		m.logf("Account avatar lookup failed: %v", err)
		return nil
	}
	data, _ := twitch.Data[usersData](r)
	if len(data.Users) == 0 || data.Users[0] == nil {
		return nil
	}
	user := data.Users[0]
	m.ownAvatarFetched = true
	m.setAvatar(user.Login, user.ProfileImageURL)
	if url, ok := m.avatars[user.Login]; ok && url != m.ownAvatar {
		m.ownAvatar = url
		if m.hooks.OwnAvatarChanged != nil {
			m.hooks.OwnAvatarChanged(url)
		}
	}
	return nil
}

// lookUpAvatar looks up the avatar of a channel none of the other sources covered, once per login.
func (m *Miner) lookUpAvatar(ctx context.Context, login string) error {
	if _, ok := m.avatars[login]; ok || m.avatarLookups[login] {
		return nil
	}
	m.avatarLookups[login] = true
	r, err := m.anonGQL1(ctx, twitch.UsersByLogin.With(twitch.Vars{"logins": []string{login}}))
	if err != nil {
		if canceled(ctx) {
			return ctx.Err()
		}
		m.logf("Avatar lookup failed: %v", err)
		return nil
	}
	if data, _ := twitch.Data[usersData](r); len(data.Users) > 0 && data.Users[0] != nil {
		m.setAvatar(login, data.Users[0].ProfileImageURL)
	}
	return nil
}
