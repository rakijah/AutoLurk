package twitch

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"strconv"
)

// WatchedStream is the stream a minute-watched event is about.
type WatchedStream struct {
	ChannelID   int64
	Login       string
	BroadcastID int64
	GameID      int64
	Game        string
}

type minuteWatched struct {
	Event      string             `json:"event"`
	Properties minuteWatchedProps `json:"properties"`
}

type minuteWatchedProps struct {
	ChannelID   string `json:"channel_id"`
	BroadcastID string `json:"broadcast_id"`
	Player      string `json:"player"`
	UserID      int64  `json:"user_id"`
	LoggedIn    bool   `json:"logged_in"`
	Live        bool   `json:"live"`
	Channel     string `json:"channel"`
	Game        string `json:"game,omitempty"`
	GameID      string `json:"game_id,omitempty"`
}

type sendEventsData struct {
	SendSpadeEvents *struct {
		StatusCode int `json:"statusCode"`
	} `json:"sendSpadeEvents"`
}

// SendMinuteWatched sends the player's "minute-watched" event, which earns channel points and watch streaks. It returns
// false if Twitch refused it. Twitch also accepts events that earn nothing.
func (c *Client) SendMinuteWatched(ctx context.Context, s WatchedStream) (bool, error) {
	// The event needs the user ID of the login.
	if err := c.Auth.Validate(ctx); err != nil {
		return false, err
	}
	props := minuteWatchedProps{
		ChannelID:   strconv.FormatInt(s.ChannelID, 10),
		BroadcastID: strconv.FormatInt(s.BroadcastID, 10),
		Player:      "site",
		UserID:      c.Auth.UserID(),
		LoggedIn:    true,
		Live:        true,
		Channel:     s.Login,
	}
	if s.GameID != 0 {
		props.Game, props.GameID = s.Game, strconv.FormatInt(s.GameID, 10)
	}
	data, err := encodeEvents([]minuteWatched{{Event: "minute-watched", Properties: props}})
	if err != nil {
		return false, err
	}
	answers, err := c.GQL(ctx, SendEvents.With(Vars{"input": Vars{"data": data}}))
	if err != nil {
		return false, err
	}
	if len(answers) == 0 {
		return false, nil
	}
	answer, _ := Decode[sendEventsData](answers[0])
	return answer.SendSpadeEvents != nil && answer.SendSpadeEvents.StatusCode == http.StatusNoContent, nil
}

// encodeEvents returns the events as base64 of gzipped JSON.
func encodeEvents(events any) (string, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if err := json.MarshalWrite(w, events); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
