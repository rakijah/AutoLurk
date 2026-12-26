package miner

import (
	"context"
	"encoding/json/jsontext"
	"slices"
	"time"

	"github.com/rakijah/autolurk/internal/model"
	"github.com/rakijah/autolurk/internal/twitch"
)

type dropMessage struct {
	Type string `json:"type"`
	Data *struct {
		DropID         string     `json:"drop_id"`
		DropInstanceID string     `json:"drop_instance_id"`
		CurrentMinutes twitch.Int `json:"current_progress_min"`
		Required       twitch.Int `json:"required_progress_min"`
	} `json:"data"`
}

type currentDropResponse struct {
	CurrentUser *struct {
		Session *struct {
			DropID string `json:"dropID"`
		} `json:"dropCurrentSession"`
	} `json:"currentUser"`
}

func (m *Miner) processDrops(ctx context.Context, _ int64, message jsontext.Value) error {
	msg, ok := decode[dropMessage](message)
	if !ok || (msg.Type != "drop-progress" && msg.Type != "drop-claim") {
		return nil
	}
	if msg.Data == nil {
		return nil
	}
	data := msg.Data
	drop := m.drops[data.DropID]
	watching := m.watching
	if msg.Type == "drop-claim" {
		if drop == nil {
			m.logf("Received a drop claim ID for a non-existing drop: %s", data.DropID)
			m.changeState(InventoryFetch)
			return nil
		}
		drop.ClaimID = data.DropInstanceID
		c := drop.Campaign
		if _, err := m.claimDrop(ctx, drop); err != nil {
			return err
		}
		m.displayDrop(drop, true)
		if err := m.sleep(ctx, 4*time.Second); err != nil {
			return err
		}
		if watching != nil {
			for range 8 {
				r, err := m.gql1(ctx, twitch.CurrentDrop.With(twitch.Vars{"channelID": idString(watching.ID)}))
				if err != nil {
					return err
				}
				current, _ := twitch.Decode[currentDropResponse](r)
				if current.CurrentUser == nil || current.CurrentUser.Session == nil || current.CurrentUser.Session.DropID != drop.ID {
					break
				}
				if err := m.sleep(ctx, 2*time.Second); err != nil {
					return err
				}
			}
		}
		if c.CanEarn(watching, false) {
			m.restartWatching()
		} else {
			m.changeState(InventoryFetch)
		}
		return nil
	}
	name := "<Unknown>"
	if drop != nil {
		name = drop.Name
	}
	m.logf("Drop update from websocket: %s (%d/%d)", name, data.CurrentMinutes, data.Required)
	if drop != nil && drop.CanEarn(m.watching, false) {
		drop.UpdateMinutes(int(data.CurrentMinutes))
		m.noteProgress(drop)
	}
	return nil
}

type notificationMessage struct {
	Type string `json:"type"`
	Data *struct {
		Notification *struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"notification"`
	} `json:"data"`
}

func (m *Miner) processNotifications(ctx context.Context, _ int64, message jsontext.Value) error {
	msg, ok := decode[notificationMessage](message)
	if !ok || msg.Type != "create-notification" || msg.Data == nil || msg.Data.Notification == nil {
		return nil
	}
	n := msg.Data.Notification
	if !slices.Contains(dropNotificationTypes, n.Type) {
		return nil
	}
	m.changeState(InventoryFetch)
	_, err := m.gql1(ctx, twitch.NotificationsDelete.With(twitch.Vars{"input": twitch.Vars{"id": n.ID}}))
	return err
}

func (m *Miner) processPoints(ctx context.Context, _ int64, message jsontext.Value) error {
	return m.points.process(ctx, message, func(id int64) *model.Channel {
		for _, w := range m.Watched() {
			if w.Channel.ID == id {
				return w.Channel
			}
		}
		return nil
	})
}
