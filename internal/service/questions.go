package service

import (
	"context"
	"net/http"

	"github.com/newo-ether/filo/internal/nativejson"
	"github.com/newo-ether/filo/internal/protocol"
)

type questionSource interface {
	Answer(context.Context, string, map[string]any) error
}

func (v *adapterView) answer(w *tracking, ctx context.Context, id string, input map[string]any) error {
	target, ok := v.Sessions.(questionSource)
	if !ok || (v.ID != codexDesktopSource && v.ID != codexCLISource) {
		return v.unsupported(w)
	}
	if len(input) != 3 || nativejson.Text(input["requestId"]) == "" || nativejson.Text(input["turnId"]) == "" || input["answers"] == nil {
		return CodexRpcError("Invalid question answer", -32602)
	}
	if err := target.Answer(ctx, id, input); err != nil {
		return err
	}
	return v.server.respond(w, http.StatusOK, map[string]bool{"answered": true})
}

func (source *userSource) Answer(ctx context.Context, id string, input map[string]any) error {
	return source.confirmMutation(ctx, id, "answer", input, "answered")
}

func (s *privateTaskSource) Answer(ctx context.Context, id string, input map[string]any) error {
	ctx, err := s.mutationContext(ctx, id, false)
	if err != nil {
		return err
	}
	if protocol.AccessBinding(ctx) == "" {
		return taskAccessChanged()
	}
	return s.TaskSessions.answerPrompt(ctx, id, input)
}

func (s *TaskSessions) answerPrompt(ctx context.Context, id string, input map[string]any) error {
	return s.mutation(func() error {
		entry, err := s.acquire(ctx, id, false)
		if err != nil {
			return err
		}
		if entry == nil {
			return activeTurnChanged()
		}
		release, err := s.bindTaskMutation(ctx, id, entry)
		if err != nil {
			return err
		}
		defer release()
		value, err := entry.native.Request("filo/task/answer", map[string]any{
			"threadId": id, "requestId": input["requestId"], "turnId": input["turnId"], "answers": input["answers"],
		})
		if err != nil {
			return err
		}
		result, _ := nativejson.Fields(value)
		if result["answered"] != true {
			return taskAccessChanged()
		}
		s.notifyChanged(id)
		return nil
	})
}
