package miner

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/store"
)

const (
	cacheMaxAge       = 24 * time.Hour
	cacheUnseenMaxAge = 48 * time.Hour
)

type cachedEntry struct {
	Fingerprint string             `json:"fingerprint"`
	FetchedAt   time.Time          `json:"fetchedAt"`
	SeenAt      time.Time          `json:"seenAt,omitzero"`
	Details     model.CampaignData `json:"details"`
}

type fetchedDetails struct {
	fingerprint string
	details     model.CampaignData
}

// CampaignCache holds campaign details shared by all accounts. It is kept on disk and only loaded during a refresh.
type CampaignCache struct {
	mu   sync.Mutex
	path string
}

func NewCampaignCache(dir string) *CampaignCache {
	return &CampaignCache{path: filepath.Join(dir, "campaigns.json")}
}

func (c *CampaignCache) load() map[string]*cachedEntry {
	entries, err := store.LoadJSON(c.path, func() map[string]*cachedEntry { return map[string]*cachedEntry{} })
	if err != nil || entries == nil {
		return map[string]*cachedEntry{}
	}
	return entries
}

// read returns the cache as it is at the start of a refresh.
func (c *CampaignCache) read() cacheSnapshot {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load()
}

// update stores fetched details and marks the listed campaigns as seen. Campaigns no account has listed for a while are dropped.
func (c *CampaignCache) update(listed []string, fetched map[string]fetchedDetails) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entries := c.load()
	now := time.Now().UTC()
	for id, f := range fetched {
		entries[id] = &cachedEntry{Fingerprint: f.fingerprint, FetchedAt: now, SeenAt: now, Details: f.details.Shared()}
	}
	for _, id := range listed {
		if e, ok := entries[id]; ok {
			e.SeenAt = now
		}
	}
	for id, e := range entries {
		seen := e.SeenAt
		if seen.IsZero() {
			seen = e.FetchedAt
		}
		if now.Sub(seen) > cacheUnseenMaxAge {
			delete(entries, id)
		}
	}
	if os.MkdirAll(filepath.Dir(c.path), 0o700) == nil {
		_ = store.WriteJSON(c.path, entries)
	}
}

type cacheSnapshot map[string]*cachedEntry

func (s cacheSnapshot) get(id, fingerprint string, allowStale bool) (model.CampaignData, bool) {
	e, ok := s[id]
	if !ok || e.Fingerprint != fingerprint || (!allowStale && time.Since(e.FetchedAt) > cacheMaxAge) {
		return model.CampaignData{}, false
	}
	return e.Details, true
}
