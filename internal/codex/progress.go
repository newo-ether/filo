package codex

import (
	"strings"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

// The plan belongs to a turn. A goal belongs to the thread and outlives turn changes.
// The parent session serializes these operations with attachment and snapshot reads.
type threadProgress struct {
	turn         string
	plan         []protocol.PlanStep
	goal         *protocol.ThreadGoal
	goalObserved bool
}

func (p *threadProgress) receive(id, method string, fields map[string]any) {
	if nativejson.Text(fields["threadId"]) != id {
		return
	}
	switch method {
	case "turn/started":
		turn, _ := nativejson.Fields(fields["turn"])
		if next := nativejson.Text(turn["id"]); next != "" && next != p.turn {
			p.turn = next
			p.plan = nil
		}
	case "turn/plan/updated":
		turn := nativejson.Text(fields["turnId"])
		if turn == "" || p.turn != "" && turn != p.turn {
			return
		}
		steps, ok := fields["plan"].([]any)
		if !ok || len(steps) > 128 {
			return
		}
		plan := make([]protocol.PlanStep, 0, len(steps))
		for _, raw := range steps {
			step, _ := nativejson.Fields(raw)
			content := strings.TrimSpace(nativejson.Text(step["step"]))
			if content == "" {
				return
			}
			status := nativejson.Text(step["status"])
			switch status {
			case "inProgress":
				status = "in_progress"
			case "pending", "completed":
			default:
				return
			}
			plan = append(plan, protocol.PlanStep{Content: content, Status: status})
		}
		if len(executorEncode(plan)) <= 65536 {
			p.turn = turn
			p.plan = plan
		}
	case "thread/goal/updated":
		if goal := readGoal(id, fields["goal"]); goal != nil {
			p.goal = goal
			p.goalObserved = true
		}
	case "thread/goal/cleared":
		p.goal = nil
		p.goalObserved = true
	}
}

func (p *threadProgress) project(runtime *protocol.Runtime, turn string) {
	if turn != "" && p.turn == turn {
		runtime.Plan = p.plan
	}
	runtime.Goal = p.goal
}

func readGoal(id string, raw any) *protocol.ThreadGoal {
	fields, _ := nativejson.Fields(raw)
	if nativejson.Text(fields["threadId"]) != id {
		return nil
	}
	objective := strings.TrimSpace(nativejson.Text(fields["objective"]))
	status := nativejson.Text(fields["status"])
	if objective == "" || len(objective) > 32768 {
		return nil
	}
	switch status {
	case "active", "paused", "blocked", "usageLimited", "budgetLimited", "complete":
		return &protocol.ThreadGoal{Objective: objective, Status: status}
	}
	return nil
}
