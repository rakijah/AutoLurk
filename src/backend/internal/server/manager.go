package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/rakijah/autolurk/internal/miner"
	"github.com/rakijah/autolurk/internal/settings"
	"github.com/rakijah/autolurk/internal/store"
)

type accountEntry struct {
	ID        string `json:"id"`
	Username  string `json:"username,omitzero"`
	AvatarURL string `json:"avatarUrl,omitzero"`
}

type running struct {
	account *Account
	cancel  context.CancelFunc
	done    chan struct{}
}

// Manager runs one Account per Twitch account. It never holds its lock while it waits for an account.
type Manager struct {
	dataDir string
	cache   *miner.CampaignCache
	log     *slog.Logger

	// changing is held while accounts are added or the intervals change, and is locked before mu.
	changing sync.Mutex

	mu       sync.Mutex
	entries  []*accountEntry
	accounts []*running
	ctx      context.Context
	// intervals is only written with both locks held.
	intervals settings.Intervals
}

// NewManager loads the account list from the data directory, creating the first account if there is none.
func NewManager(dataDir string, log *slog.Logger) (*Manager, error) {
	m := &Manager{dataDir: dataDir, cache: miner.NewCampaignCache(filepath.Join(dataDir, "cache")), log: log}
	entries, err := store.LoadJSON(m.listPath(), func() []*accountEntry { return nil })
	if unreadable(err) {
		return nil, fmt.Errorf("loading the account list: %w", err)
	}
	if err != nil {
		log.Error("Loading the account list failed", "error", err)
	}
	entries = slices.DeleteFunc(entries, func(e *accountEntry) bool { return e == nil || e.ID == "" })
	if len(entries) == 0 {
		entries = append(entries, &accountEntry{ID: newID()})
	}
	m.entries = entries
	if err := m.loadIntervals(); err != nil {
		return nil, err
	}
	m.saveList()
	for _, e := range entries {
		a, err := m.create(e)
		if err != nil {
			return nil, err
		}
		m.accounts = append(m.accounts, &running{account: a})
	}
	return m, nil
}

func (m *Manager) listPath() string { return filepath.Join(m.dataDir, "accounts.json") }

func (m *Manager) accountDir(id string) string { return filepath.Join(m.dataDir, "accounts", id) }

func (m *Manager) settingsPath() string { return filepath.Join(m.dataDir, "settings.json") }

// loadIntervals reads the intervals. Without a saved file, they come from the first account, whose settings had them
// before they applied to all accounts.
func (m *Manager) loadIntervals() error {
	var firstErr error
	intervals, err := store.LoadJSON(m.settingsPath(), func() settings.Intervals {
		i := settings.DefaultIntervals()
		data, err := os.ReadFile(accountPaths{m.accountDir(m.entries[0].ID)}.settings())
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				firstErr = err
			}
			return i
		}
		if err := json.Unmarshal(data, &i); err != nil {
			return settings.DefaultIntervals()
		}
		return i
	})
	if unreadable(err) {
		return fmt.Errorf("loading the global settings: %w", err)
	}
	if err != nil {
		m.log.Error("Loading the global settings failed", "error", err)
	}
	if firstErr != nil {
		return fmt.Errorf("loading the intervals: %w", firstErr)
	}
	intervals.Normalize()
	m.intervals = intervals
	// The accounts drop their own values the next time they are saved.
	if err := store.WriteJSON(m.settingsPath(), intervals); err != nil {
		m.log.Error("Saving the global settings failed", "error", err)
	}
	return nil
}

func (m *Manager) Intervals() settings.Intervals {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.intervals
}

// SetIntervals changes the intervals of all accounts and returns an error message, or "" if it did.
func (m *Manager) SetIntervals(i settings.Intervals) string {
	i.Normalize()
	m.changing.Lock()
	defer m.changing.Unlock()
	if err := store.WriteJSON(m.settingsPath(), i); err != nil {
		m.log.Error("Saving the global settings failed", "error", err)
		return "Saving the settings failed"
	}
	m.mu.Lock()
	m.intervals = i
	m.mu.Unlock()
	for _, a := range m.list() {
		a.setIntervals(i)
	}
	return ""
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *Manager) create(e *accountEntry) (*Account, error) {
	var a *Account
	label := func() string {
		m.mu.Lock()
		several := len(m.accounts) > 1
		m.mu.Unlock()
		if !several {
			return ""
		}
		name := e.ID
		a.miner.View(func() {
			if a.username != "" {
				name = a.username
			}
		})
		return name
	}
	a, err := newAccount(e.ID, m.accountDir(e.ID), m.cache, label, m.log)
	if err != nil {
		return nil, err
	}
	a.miner.Intervals = m.Intervals()
	a.username = e.Username
	a.avatarURL = e.AvatarURL
	a.onUsername = func(username string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		e.Username = username
		m.saveList()
	}
	a.onAvatar = func(url string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		e.AvatarURL = url
		m.saveList()
	}
	return a, nil
}

// Run runs the accounts until ctx ends, then waits for them to stop.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	for _, r := range m.accounts {
		m.start(r)
	}
	m.mu.Unlock()
	<-ctx.Done()
	m.mu.Lock()
	accounts := slices.Clone(m.accounts)
	m.mu.Unlock()
	for _, r := range accounts {
		<-r.done
	}
}

// start runs the account; call it with the lock held.
func (m *Manager) start(r *running) {
	ctx, cancel := context.WithCancel(m.ctx)
	r.cancel = cancel
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		r.account.Run(ctx)
	}()
}

func (m *Manager) Get(id string) *Account {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.accounts {
		if r.account.ID == id {
			return r.account
		}
	}
	return nil
}

func (m *Manager) list() []*Account {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Account, len(m.accounts))
	for i, r := range m.accounts {
		out[i] = r.account
	}
	return out
}

func (m *Manager) List() []accountDTO {
	out := []accountDTO{}
	for _, a := range m.list() {
		out = append(out, a.summary())
	}
	return out
}

// ReportWatching passes the channels a browser plays to their accounts, by lower-case username.
// It returns the usernames in watching that have an account.
func (m *Manager) ReportWatching(ctx context.Context, browser string, watching map[string][]miner.ReportedStream) []string {
	matched := []string{}
	var wg sync.WaitGroup
	for _, a := range m.list() {
		username := strings.ToLower(a.name())
		streams, ok := watching[username]
		if ok {
			matched = append(matched, username)
		}
		wg.Go(func() { a.miner.ReportWatching(ctx, browser, streams) })
	}
	wg.Wait()
	return matched
}

// PingAll returns once no account is blocked.
func (m *Manager) PingAll() {
	var wg sync.WaitGroup
	for _, a := range m.list() {
		wg.Go(a.ping)
	}
	wg.Wait()
}

func (m *Manager) Add() (string, error) {
	m.changing.Lock()
	defer m.changing.Unlock()
	e := &accountEntry{ID: newID()}
	a, err := m.create(e)
	if err != nil {
		return "", err
	}
	r := &running{account: a}
	m.mu.Lock()
	m.entries = append(m.entries, e)
	m.accounts = append(m.accounts, r)
	m.saveList()
	if m.ctx != nil {
		m.start(r)
	}
	m.mu.Unlock()
	m.log.Info("Added account", "account", e.ID)
	return e.ID, nil
}

// Reorder puts the accounts in the given order and returns an error message, or "" if it did.
func (m *Manager) Reorder(ids []string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := make([]string, len(m.entries))
	for i, e := range m.entries {
		current[i] = e.ID
	}
	sorted := slices.Sorted(slices.Values(ids))
	slices.Sort(current)
	if ids == nil || !slices.Equal(sorted, current) {
		return "The account list has changed. Reload the page."
	}
	slices.SortStableFunc(m.entries, func(a, b *accountEntry) int { return slices.Index(ids, a.ID) - slices.Index(ids, b.ID) })
	slices.SortStableFunc(m.accounts, func(a, b *running) int {
		return slices.Index(ids, a.account.ID) - slices.Index(ids, b.account.ID)
	})
	m.saveList()
	return ""
}

// Remove stops the account, logs it out and deletes its files. It returns an error message, or "" if it did.
func (m *Manager) Remove(id string) string {
	m.mu.Lock()
	i := slices.IndexFunc(m.accounts, func(r *running) bool { return r.account.ID == id })
	if i < 0 {
		m.mu.Unlock()
		return "This account doesn't exist"
	}
	if len(m.accounts) == 1 {
		m.mu.Unlock()
		return "The last account can't be removed"
	}
	r := m.accounts[i]
	m.accounts = slices.Delete(m.accounts, i, i+1)
	m.entries = slices.DeleteFunc(m.entries, func(e *accountEntry) bool { return e.ID == id })
	m.saveList()
	m.mu.Unlock()

	r.account.revokeLogin()
	if r.cancel != nil {
		r.cancel()
		<-r.done
	}
	if err := os.RemoveAll(m.accountDir(id)); err != nil {
		m.log.Warn("Deleting the files of the account failed", "account", id, "error", err)
	}
	m.log.Info("Removed account", "account", id)
	return ""
}

// saveList writes the account list; call it with the lock held.
func (m *Manager) saveList() {
	if err := store.WriteJSON(m.listPath(), m.entries); err != nil {
		m.log.Error("Saving the account list failed", "error", err)
	}
}
