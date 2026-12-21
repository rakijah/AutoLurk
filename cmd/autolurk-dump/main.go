// Command autolurk-dump logs in to Twitch and prints the raw inventory and campaign responses, for development.
package main

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"github.com/rakijah/autolurk/internal/twitch"
)

func main() {
	session := flag.String("session", "session.json", "session file, created on first login")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, *session)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, sessionPath string) error {
	login := twitch.NewLogin()
	prompted := ""
	login.OnUpdate = func() {
		state := login.State()
		if state.AuthorizeURL == "" || state.AuthorizeURL == prompted {
			return
		}
		prompted = state.AuthorizeURL
		go readRedirect(login, state.AuthorizeURL)
	}
	print := func(s string) { fmt.Fprintln(os.Stderr, s) }
	client := twitch.NewClient(twitch.AndroidApp, login, &twitch.SessionStore{Path: sessionPath}, print)
	defer client.Close()
	if err := client.Auth.Validate(ctx); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Logged in as", login.State().Username)
	responses, err := client.GQL(ctx, twitch.Inventory, twitch.Campaigns)
	if err != nil {
		return err
	}
	out := map[string]jsontext.Value{"inventory": responses[0], "campaigns": responses[1]}
	encoded, err := jsonIndent(out)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(encoded)
	return err
}

func readRedirect(login *twitch.Login, authorizeURL string) {
	fmt.Fprintf(os.Stderr, "Open %s, log in and paste the address Twitch shows afterwards:\n", authorizeURL)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return
	}
	u, err := url.Parse(strings.TrimSpace(line))
	if err != nil || !login.Complete(u) {
		fmt.Fprintln(os.Stderr, "That address doesn't belong to the login link")
	}
}

func jsonIndent(v any) ([]byte, error) {
	data, err := json.Marshal(v, jsontext.WithIndent("  "))
	return append(data, '\n'), err
}
