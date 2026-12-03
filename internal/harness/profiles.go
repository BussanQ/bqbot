package harness

import (
	"errors"
	"fmt"
	"strings"

	"bqbot/internal/store"
)

// primaryContextLocked describes the roster at the start of a private
// turn. Only activity counts leave a teammate's conversation.
func (h *Harness) primaryContextLocked(id string) (string, error) {
	bots, err := h.Store.Bots()
	if err != nil {
		return "", err
	}
	var context strings.Builder
	context.WriteString("\nYou are the person's primary Bot. Coordinate with relevant teammates when useful and bring their results back here. Current teammate activity:")
	for _, bot := range bots {
		if bot.ID == id {
			continue
		}
		status := "idle"
		for _, t := range h.running {
			if t.bot.ID != bot.ID {
				continue
			}
			status = "working"
			if len(t.pending) != 0 {
				status = "waiting for user input"
				break
			}
		}
		fmt.Fprintf(&context, "\n- %s: %s, queued: %d", bot.Name, status, len(h.queues[bot.ID]))
	}
	return context.String(), nil
}

// SetPrimaryBot also refreshes other clients because two profiles can change.
func (h *Harness) SetPrimaryBot(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.deleting[id] {
		return errors.New("bot is closing")
	}
	if err := h.Store.SetPrimaryBot(id); err != nil {
		return err
	}
	h.metadataLocked(Update{BotID: id})
	return nil
}

// SaveProfile serializes profile edits with deletion and notifies live clients.
func (h *Harness) SaveProfile(bot store.Bot) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.deleting[bot.ID] {
		return errors.New("bot is closing")
	}
	if err := h.Store.SaveProfile(bot); err != nil {
		return err
	}
	saved, err := h.Bot(bot.ID)
	if err != nil {
		return err
	}
	h.metadataLocked(Update{BotID: bot.ID, Bot: &saved})
	return nil
}

// CloneBot copies a profile without racing deletion or copying runtime state.
func (h *Harness) CloneBot(id string) (store.Bot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.deleting[id] {
		return store.Bot{}, errors.New("bot is closing")
	}
	bot, err := h.Store.CloneBot(id)
	if err == nil {
		h.metadataLocked(Update{BotID: bot.ID, Bot: &bot})
	}
	return bot, err
}

// UpdateModelOptions changes only composer settings, on the bot and engine the
// person actually opened. An old picker cannot recreate a bot or revert a profile edit.
func (h *Harness) UpdateModelOptions(id string, options store.Bot, validate func(store.Bot) error) error {
	return h.UpdateProfile(id, func(b *store.Bot) error {
		if b.Engine != options.Engine {
			return errors.New("伙伴的 Agent 已切换，请重新打开模型列表")
		}
		if options.ModelProvider != "" && options.ModelProvider != b.ModelProvider {
			return errors.New("模型连接已切换，请重新打开模型列表")
		}
		b.Model, b.Effort, b.ApprovalMode = options.Model, options.Effort, options.ApprovalMode
		return validate(*b)
	})
}

// UpdateProfile edits an existing partner under the same lock as deletion and notifies clients.
func (h *Harness) UpdateProfile(id string, edit func(*store.Bot) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.deleting[id] {
		return errors.New("伙伴已关闭")
	}
	b, err := h.Bot(id)
	if err != nil {
		return err
	}
	if err = edit(&b); err != nil {
		return err
	}
	if err = h.Store.SaveProfile(b); err != nil {
		return err
	}
	saved, err := h.Bot(id)
	if err != nil {
		return err
	}
	h.metadataLocked(Update{BotID: id, Bot: &saved})
	return nil
}
