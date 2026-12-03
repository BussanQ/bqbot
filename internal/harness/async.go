package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bqbot/internal/mcp"
	"bqbot/internal/store"
)

type coordinationChain struct {
	count    int
	latest   *turn
	canceled bool
}

// asyncJob remains active until its result has been delivered to the source.
// parent links an incoming assignment to work delegated while answering it.
type asyncJob struct {
	botID, threadID, roomID      string
	target, wake, source, latest *turn
	parent                       *asyncJob
	assignment                   store.Assignment
	pending                      int
	finished                     bool
	canceled                     bool
	directRoomReply              bool
}

const handoffResultInstruction = "Use the teammate results below to answer the original request. Give the person the conclusion in their language. Keep coordination details and assignment identifiers internal. Use coordinate_bots with mode rework if an acceptance criterion was missed."

func (h *Harness) dispatch(from *turn, name, question string) (string, error) {
	return h.dispatchThread(from, name, question, "")
}
func (h *Harness) dispatchThread(from *turn, name, question, mode string) (string, error) {
	receipts, err := h.coordinate(from, mcp.CoordinateRequest{Assignments: []mcp.AssignmentRequest{{Bot: name, Task: question, Thread: mode}}})
	if err != nil {
		return "", err
	}
	data, _ := json.Marshal(receipts[0])
	return string(data), nil
}
func (h *Harness) cancelJobsLocked(match func(*asyncJob) bool) []<-chan struct{} {
	selected := map[*asyncJob]bool{}
	for j := range h.jobs {
		for ancestor := j; ancestor != nil; ancestor = ancestor.parent {
			if match(ancestor) {
				for p := j; p != nil; p = p.parent {
					selected[p] = true
				}
				break
			}
		}
	}
	for j := range h.jobs {
		for p := j; p != nil; p = p.parent {
			if selected[p] {
				selected[j] = true
				break
			}
		}
	}
	var waits []<-chan struct{}
	for j := range selected {
		j.canceled = true
		if j.source != nil && j.source.chain != nil {
			j.source.chain.canceled = true
		}
		j.assignment.Status = "canceled"
		j.assignment.Error = "assignment canceled"
		if err := h.Store.SaveAssignment(j.assignment); err != nil {
			h.publishLocked(j.target, Update{BotID: j.target.bot.ID, Err: err})
		}
		for _, t := range []*turn{j.target, j.wake} {
			if t == nil {
				continue
			}
			waits = append(waits, t.done)
			t.cancel()
			if h.running[t.reply.ID] == t {
				h.cancelInputsLocked(t)
			} else {
				h.cancelQueuedLocked(t)
			}
		}
	}
	h.cleanCanceledJobsLocked()
	for j := range selected {
		h.deliverRoomReportsLocked(j.source)
	}
	return waits
}
func (h *Harness) cleanCanceledJobsLocked() {
	for j := range h.jobs {
		if !j.canceled {
			continue
		}
		finished := true
		for _, t := range []*turn{j.target, j.wake} {
			if t == nil {
				continue
			}
			select {
			case <-t.done:
			default:
				finished = false
			}
		}
		if finished {
			delete(h.jobs, j)
		}
	}
}

// completeJobLocked runs after this engine turn is durably recorded. A target
// with outstanding children reports only after the last result continuation.
func (h *Harness) completeJobLocked(t *turn) {
	if delivery := t.delivery; delivery != nil {
		delete(h.jobs, delivery)
		if delivery.parent != nil && delivery.parent.pending > 0 {
			delivery.parent.pending--
		}
	}
	j := t.job
	if j == nil {
		h.cleanCanceledJobsLocked()
		return
	}
	if j.canceled || h.closed {
		h.cleanCanceledJobsLocked()
		return
	}
	j.latest = t
	if j.pending > 0 {
		j.assignment.Status = "waiting"
		if err := h.Store.SaveAssignment(j.assignment); err != nil {
			t.err = errors.Join(t.err, err)
		}
		return
	}
	h.finishAssignmentLocked(j, t)
}
func (h *Harness) finishAssignmentLocked(j *asyncJob, t *turn) {
	if j.finished || j.canceled {
		return
	}
	j.finished = true
	j.assignment.Result = t.result.Text
	j.assignment.Status = "completed"
	if t.err != nil {
		j.assignment.Status = "failed"
		j.assignment.Error = t.err.Error()
		if errors.Is(t.err, context.Canceled) {
			j.assignment.Status = "canceled"
		}
	}
	if err := h.Store.SaveAssignment(j.assignment); err != nil {
		t.err = errors.Join(t.err, err)
		j.assignment.Status = "failed"
		j.assignment.Error = err.Error()
	}
	if j.directRoomReply || j.assignment.Reply == "none" || errors.Is(t.err, context.Canceled) || h.closed || h.deleting[j.botID] || h.closingScopes[j.threadID] || h.closingScopes[j.roomID] {
		delete(h.jobs, j)
		return
	}
	if j.roomID != "" {
		h.deliverRoomReportsLocked(j.source)
		return
	}
	h.resumeWithReportsLocked(j, []*asyncJob{j})
}

// Wait for the source to finish dispatching and all siblings to finish their
// work. A room sees one synthesis even when several results arrive together.
func (h *Harness) deliverRoomReportsLocked(source *turn) {
	if source == nil || len(source.roomReports) == 0 || h.running[source.reply.ID] == source {
		return
	}
	var reports []*asyncJob
	for _, j := range source.roomReports {
		if !j.canceled {
			if !j.finished {
				return
			}
			reports = append(reports, j)
		}
	}
	source.roomReports = nil
	if len(reports) == 0 {
		return
	}
	last := reports[len(reports)-1]
	for _, j := range reports[:len(reports)-1] {
		delete(h.jobs, j)
		if j.parent != nil {
			j.parent.pending--
		}
	}
	h.resumeWithReportsLocked(last, reports)
}

func (h *Harness) resumeWithReportsLocked(j *asyncJob, reports []*asyncJob) {
	if h.closed || h.deleting[j.botID] || h.closingScopes[j.threadID] || h.closingScopes[j.roomID] {
		delete(h.jobs, j)
		return
	}
	bot, err := h.Bot(j.botID)
	if err != nil {
		delete(h.jobs, j)
		return
	}
	thread, err := h.Store.Thread(j.threadID)
	if err != nil || thread.Closed {
		delete(h.jobs, j)
		return
	}
	var results, details []string
	for _, report := range reports {
		a := report.assignment
		result := a.Result
		if a.Status == "failed" {
			result = a.Error
		}
		if len(reports) > 1 {
			result = report.target.bot.Name + ": " + result
		}
		results = append(results, result)
		detail := fmt.Sprintf("%s: %s (assignment %s), task %q.", report.target.bot.Name, a.Status, a.ID, a.Task)
		if a.DoneWhen != "" {
			detail += fmt.Sprintf(" Acceptance criterion: %q.", a.DoneWhen)
		}
		details = append(details, detail)
	}
	wake := newTurn(context.Background(), bot, store.Message{ID: store.NewID(), Role: "user", From: j.target.bot.Name, BotID: j.target.bot.ID, ToBotID: bot.ID, Text: strings.Join(results, "\n\n"), At: time.Now()}, nil)
	wake.reportDetails = strings.Join(details, "\n")
	wake.thread = thread
	wake.originChat, wake.originMessage = j.source.originChat, j.source.originMessage
	wake.reply.RequestID = j.source.reply.RequestID
	wake.user.RequestID = j.source.reply.RequestID
	wake.roomID = j.roomID
	wake.wake = true
	wake.depth = j.source.depth
	wake.ancestors = append([]string{}, j.source.ancestors...)
	wake.chain = j.source.chain
	wake.consult = j.source.consult
	wake.job = j.parent
	wake.delivery = j
	wake.asker = j.source.asker
	wake.askerName = j.source.askerName
	j.wake = wake
	if err = h.enqueueLocked(wake); err != nil {
		delete(h.jobs, j)
		if j.parent != nil && j.parent.pending > 0 {
			j.parent.pending--
			j.parent.assignment.Status = "failed"
			j.parent.assignment.Error = "result delivery failed: " + err.Error()
			_ = h.Store.SaveAssignment(j.parent.assignment)
		}
	}
}
