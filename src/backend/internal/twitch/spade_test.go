package twitch

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSendMinuteWatched(t *testing.T) {
	stream := WatchedStream{ChannelID: 12, Login: "someone", BroadcastID: 34, GameID: 56, Game: "Just Chatting"}
	for name, tt := range map[string]struct {
		answer string
		sent   bool
	}{
		"accepted": {`[{"data":{"sendSpadeEvents":{"statusCode":204}}}]`, true},
		"refused":  {`[{"data":{"sendSpadeEvents":{"statusCode":400}}}]`, false},
		"missing":  {`[{"data":{"sendSpadeEvents":null}}]`, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := NewClient(AndroidApp, NewLogin(), &SessionStore{}, func(string) {})
			defer c.Close()
			c.Auth.accessToken, c.Auth.userID = "token", 78
			close(c.Auth.loggedIn)
			c.Auth.expiresAt = time.Now().Add(24 * time.Hour)
			var request []struct {
				Variables struct {
					Input struct{ Data, Repository, Encoding string }
				}
			}
			var authorization string
			c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != gqlURL {
					t.Errorf("request to %s", r.URL)
				}
				authorization = r.Header.Get("Authorization")
				if err := json.UnmarshalRead(r.Body, &request, json.MatchCaseInsensitiveNames(true)); err != nil {
					t.Error(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tt.answer))}, nil
			})
			sent, err := c.SendMinuteWatched(t.Context(), stream)
			if err != nil || sent != tt.sent {
				t.Fatalf("sent = %t, %v", sent, err)
			}
			if authorization != "OAuth token" || len(request) != 1 {
				t.Fatalf("authorization = %q, %d operations", authorization, len(request))
			}
			input := request[0].Variables.Input
			if input.Repository != "twilight" || input.Encoding != "GZIP_B64" {
				t.Errorf("input = %+v", input)
			}
			unzipped, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(input.Data)))
			if err != nil {
				t.Fatal(err)
			}
			var events []map[string]any
			if err := json.UnmarshalRead(unzipped, &events); err != nil {
				t.Fatal(err)
			}
			want := []map[string]any{{"event": "minute-watched", "properties": map[string]any{
				"channel_id": "12", "broadcast_id": "34", "player": "site", "user_id": float64(78), "logged_in": true,
				"live": true, "channel": "someone", "game": "Just Chatting", "game_id": "56",
			}}}
			if !reflect.DeepEqual(events, want) {
				t.Errorf("events = %v", events)
			}
		})
	}
}
