package model

import (
	"context"
	"time"
)

// Channel is a Twitch channel and its stream while it is live.
type Channel struct {
	ID       int64
	Login    string
	ACLBased bool

	IsWatching    bool
	StatusChecked bool
	DisplayName   string
	Stream        *LiveStream
	// The pending online check, nil if there is none.
	PendingCheck      *PendingCheck
	LastMinuteWatched time.Time
}

func ACLChannel(data UserData) *Channel {
	return &Channel{ID: int64(data.ID), Login: data.Name, DisplayName: data.DisplayName, ACLBased: true}
}

func UserChannel(id int64, login, displayName string) *Channel {
	return &Channel{ID: id, Login: login, DisplayName: displayName}
}

func (c *Channel) Name() string { return pick(c.DisplayName, c.Login) }

func (c *Channel) Online() bool { return c.Stream != nil }

func (c *Channel) Offline() bool { return c.Stream == nil && c.PendingCheck == nil }

func (c *Channel) PendingOnline() bool { return c.Stream == nil && c.PendingCheck != nil }

func (c *Channel) Game() *Game {
	if c.Stream == nil {
		return nil
	}
	return c.Stream.Game
}

func (c *Channel) Viewers() (int, bool) {
	if c.Stream == nil {
		return 0, false
	}
	return c.Stream.Viewers, true
}

func (c *Channel) DropsEnabled() bool { return c.Stream != nil && c.Stream.DropsEnabled }

// PendingCheck is an online check that runs after a delay.
type PendingCheck struct{ Cancel context.CancelFunc }

// Remove cancels the pending online check.
func (c *Channel) Remove() {
	if c.PendingCheck != nil {
		c.PendingCheck.Cancel()
		c.PendingCheck = nil
	}
}

func (c *Channel) Is(other *Channel) bool { return other != nil && c != nil && c.ID == other.ID }

// LiveStream is a live broadcast of a channel.
type LiveStream struct {
	BroadcastID  int64
	Game         *Game
	Viewers      int
	Title        string
	DropsEnabled bool
	StreamURL    string
}

func gamePtr(data *GameData) *Game {
	if data == nil {
		return nil
	}
	g := NewGame(*data)
	return &g
}

// StreamFromUser reads the stream of a live channel. dropsEnabled is the default for drops.
func StreamFromUser(user StreamUser, dropsEnabled bool) *LiveStream {
	s := &LiveStream{BroadcastID: int64(user.Stream.ID), Viewers: int(user.Stream.ViewersCount), DropsEnabled: dropsEnabled}
	if user.BroadcastSettings != nil {
		s.Game = gamePtr(user.BroadcastSettings.Game)
		s.Title = user.BroadcastSettings.Title
	}
	return s
}

// DirectoryChannel creates a live channel from a game directory listing.
func DirectoryChannel(data DirectoryStream, dropsEnabled bool) *Channel {
	b := data.Broadcaster
	c := UserChannel(int64(b.ID), b.Login, b.DisplayName)
	c.Stream = &LiveStream{
		BroadcastID:  int64(data.ID),
		Game:         gamePtr(data.Game),
		Viewers:      int(data.ViewersCount),
		Title:        data.Title,
		DropsEnabled: dropsEnabled,
	}
	return c
}
