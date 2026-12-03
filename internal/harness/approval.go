package harness

import (
	"context"
	"errors"
	"fmt"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

type pendingInput struct {
	request driver.InputRequest
	answer  chan driver.InputReply
}

func (h *Harness) requestInput(ctx context.Context, t *turn, req driver.InputRequest) (driver.InputReply, error) {
	h.mu.Lock()
	if t.ctx.Err() != nil || ctx.Err() != nil || h.running[t.reply.ID] != t {
		h.mu.Unlock()
		return driver.InputReply{}, context.Canceled
	}
	if req.Kind != "question" && req.Kind != "takeover" {
		h.mu.Unlock()
		return driver.InputReply{}, fmt.Errorf("unsupported human input kind %q", req.Kind)
	}
	if req.Kind == "takeover" && (t.takeover == nil || req.ID != t.takeover.id || req.Target != t.takeover.target) {
		h.mu.Unlock()
		return driver.InputReply{}, errors.New("无效的工作区接管请求")
	}
	if req.ID == "" {
		req.ID = store.NewID()
	}
	if t.inputIDs[req.ID] {
		h.mu.Unlock()
		return driver.InputReply{}, errors.New("duplicate input request ID")
	}
	t.inputIDs[req.ID] = true
	t.output = true // never replay a turn after it requested human input
	// Provider IDs belong to their native process. Expose a fresh handle so a
	// delayed answer cannot resolve another concurrent or subsequent task.
	if req.Kind != "takeover" {
		req.ID = store.NewID()
	}
	req.BotID, req.MessageID = t.bot.ID, t.reply.RequestID
	if t.originMessage != "" {
		req.MessageID = t.originMessage
	}
	req.Options = append([]string(nil), req.Options...)
	if err := h.publishLocked(t, Update{BotID: t.bot.ID, Busy: true, Approval: &req}); err != nil {
		h.mu.Unlock()
		return driver.InputReply{}, err
	}
	p := &pendingInput{request: req, answer: make(chan driver.InputReply, 1)}
	t.pending[req.ID] = p
	h.mu.Unlock()
	select {
	case decision := <-p.answer:
		if err := t.contextErr(); err != nil {
			return driver.InputReply{}, err
		}
		if err := ctx.Err(); err != nil {
			return driver.InputReply{}, err
		}
		return decision, nil
	case <-ctx.Done():
	case <-t.ctx.Done():
	}
	h.mu.Lock()
	if t.pending[req.ID] == p {
		delete(t.pending, req.ID)
		h.publishLocked(t, Update{BotID: t.bot.ID, Busy: true, ResolvedApproval: req.ID})
	}
	h.mu.Unlock()
	if ctx.Err() != nil {
		return driver.InputReply{}, ctx.Err()
	}
	return driver.InputReply{}, context.Canceled
}

func (h *Harness) inputTurnLocked(bot, id string) *turn {
	for _, active := range h.running {
		if active.bot.ID == bot && active.pending[id] != nil {
			return active
		}
	}
	return nil
}

// AnswerInput responds to a single-use question or browser takeover request.
func (h *Harness) AnswerInput(botID, id string, decision driver.InputReply) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.inputTurnLocked(botID, id)
	if t == nil || t.ctx.Err() != nil {
		return errors.New("turn is no longer active")
	}
	p := t.pending[id]
	if p == nil {
		return errors.New("input request is no longer pending")
	}
	switch p.request.Kind {
	case "takeover":
		if decision.Outcome != "deny" && (decision.Outcome != "answer" || decision.Answer != "done" || t.takeover == nil || !t.takeover.opened) {
			return errors.New("请打开请求中的工作区，处理完毕后再继续")
		}
	case "question":
		if decision.Outcome != "answer" && decision.Outcome != "deny" {
			return errors.New("question requires answer or deny")
		}
	default:
		return errors.New("request does not accept a human answer")
	}
	if err := h.publishLocked(t, Update{BotID: botID, Busy: true, ResolvedApproval: id, Decision: &decision}); err != nil {
		return err
	}
	delete(t.pending, id)
	p.answer <- decision
	return nil
}
func (h *Harness) cancelInputsLocked(t *turn) {
	for id := range t.pending {
		delete(t.pending, id)
		h.publishLocked(t, Update{BotID: t.bot.ID, Busy: true, ResolvedApproval: id})
	}
}
