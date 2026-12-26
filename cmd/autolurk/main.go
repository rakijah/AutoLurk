// Command autolurk mines Twitch drops, channel points and watch streaks, with a web interface.
package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/rakijah/autolurk/internal/server"
	"github.com/rakijah/autolurk/internal/store"
)

const (
	formatVersion   = 2
	shutdownTimeout = 10 * time.Second
)

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	healthcheck := flag.Bool("healthcheck", false, "check that a running server is healthy, for Docker")
	flag.Parse()
	if *healthcheck {
		os.Exit(checkHealth(*addr))
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(*addr, log); err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

func run(addr string, log *slog.Logger) error {
	dataDir := os.Getenv("AUTOLURK_DATA")
	if dataDir == "" {
		dataDir = "data"
	}
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	if err := checkFormat(dataDir); err != nil {
		return err
	}
	files := server.EmbeddedFiles()
	if dir := os.Getenv("AUTOLURK_WWWROOT"); dir != "" {
		files = os.DirFS(dir)
	}
	if _, err := fs.Stat(files, "index.html"); err != nil {
		log.Warn("The web interface is missing, build it with npm run build in src/AutoLurk.Client")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	auth, err := server.LoadAuth(dataDir, log)
	if err != nil {
		return err
	}
	accounts, err := server.NewManager(dataDir, log)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(accounts, auth, files, server.ParseHosts(os.Getenv("AUTOLURK_HOSTS")), ctx.Done()),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	log.Info("Listening", "address", listener.Addr().String(), "data", dataDir)

	mining := make(chan struct{})
	go func() {
		defer close(mining)
		accounts.Run(ctx)
	}()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()

	select {
	case err := <-serveErr:
		stop()
		<-mining
		return err
	case <-ctx.Done():
	}
	log.Info("Shutting down")
	deadline := time.After(shutdownTimeout)
	if err := server.Shutdown(srv, shutdownTimeout); err != nil {
		log.Warn("Requests did not finish in time", "error", err)
	}
	select {
	case <-mining:
	case <-deadline:
		log.Warn("Accounts did not stop in time")
	}
	return nil
}

type format struct {
	Version int `json:"version"`
}

// checkFormat refuses data from another version, and marks a new data directory as this version's.
func checkFormat(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dataDir, "format.json")
	data, err := os.ReadFile(path)
	if err == nil {
		var f format
		if err := json.Unmarshal(data, &f); err != nil {
			return fmt.Errorf("%s is invalid: %w", path, err)
		}
		if f.Version != formatVersion {
			return fmt.Errorf("the data in %s has format version %d, this version of AutoLurk reads version %d",
				dataDir, f.Version, formatVersion)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errors.New("1.x data found, see the 2.0.0 release notes")
	}
	return store.WriteJSON(path, format{Version: formatVersion})
}

// checkHealth asks the local server for its health and returns the exit code.
func checkHealth(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		port = "8080"
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
	if err != nil {
		return 1
	}
	if hosts := server.ParseHosts(os.Getenv("AUTOLURK_HOSTS")); len(hosts) > 0 && !strings.Contains(hosts[0], "*") {
		req.Host = hosts[0]
	}
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
