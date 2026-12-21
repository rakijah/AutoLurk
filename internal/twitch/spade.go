package twitch

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
)

var (
	settingsRegex = regexp.MustCompile(`https://(?:static\.twitchcdn\.net|assets\.twitch\.tv)/config/settings\.[^"']*?\.js`)
	spadeRegex    = regexp.MustCompile(`"spade_url":"(.*?)"`)

	// The spade URL is the same for every account and channel, so all accounts share it.
	spadeMu  sync.Mutex
	spadeURL string
)

type minuteWatched struct {
	Event      string             `json:"event"`
	Properties minuteWatchedProps `json:"properties"`
}

type minuteWatchedProps struct {
	ChannelID   string `json:"channel_id"`
	BroadcastID string `json:"broadcast_id"`
	Player      string `json:"player"`
	UserID      int64  `json:"user_id"`
	Live        bool   `json:"live"`
	Channel     string `json:"channel"`
}

// SendMinuteWatched sends the player's "minute-watched" event, which earns channel points.
func (c *Client) SendMinuteWatched(ctx context.Context, channelID int64, login string, broadcastID int64) (bool, error) {
	target, err := c.spadeURL(ctx, login)
	if err != nil {
		return false, err
	}
	payload, err := json.Marshal([]minuteWatched{{
		Event: "minute-watched",
		Properties: minuteWatchedProps{
			ChannelID:   strconv.FormatInt(channelID, 10),
			BroadcastID: strconv.FormatInt(broadcastID, 10),
			Player:      "site",
			UserID:      c.Auth.UserID(),
			Live:        true,
			Channel:     login,
		},
	}})
	if err != nil {
		return false, err
	}
	status, err := c.WebPostForm(ctx, target, url.Values{"data": {base64.StdEncoding.EncodeToString(payload)}})
	if err != nil {
		return false, err
	}
	if status == http.StatusNoContent {
		return true, nil
	}
	spadeMu.Lock()
	if spadeURL == target {
		spadeURL = ""
	}
	spadeMu.Unlock()
	return false, nil
}

func (c *Client) spadeURL(ctx context.Context, login string) (string, error) {
	spadeMu.Lock()
	defer spadeMu.Unlock()
	if spadeURL != "" {
		return spadeURL, nil
	}
	settings, err := c.WebFind(ctx, "https://www.twitch.tv/"+url.PathEscape(login), settingsRegex)
	if err != nil {
		return "", err
	}
	if settings == nil {
		return "", errors.New("twitch settings script not found")
	}
	spade, err := c.WebFind(ctx, settings[0], spadeRegex)
	if err != nil {
		return "", err
	}
	if spade == nil {
		return "", errors.New("twitch spade URL not found")
	}
	u, err := url.Parse(spade[1])
	if err != nil || !u.IsAbs() {
		return "", errors.New("twitch spade URL not found")
	}
	spadeURL = u.String()
	return spadeURL, nil
}
