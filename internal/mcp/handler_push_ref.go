package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/anutron/iris/internal/argus"
	"github.com/anutron/iris/internal/verbs"
)

type pushRefInput struct {
	TaskID string `json:"task_id"`
	verbs.PushRefOptions
	WaitSeconds *int `json:"wait_seconds,omitempty"`
}

func NewPushRefHandler(client *argus.Client, runs *RunRegistry) Handler {
	return HandlerFunc(func(ctx context.Context, input json.RawMessage) Response {
		ctx, cancel := context.WithTimeout(ctx, MaxRunWaitSeconds*time.Second)
		defer cancel()
		var in pushRefInput
		if response := decodeInput("iris:push_ref", input, &in); response != nil {
			return *response
		}
		if in.TaskID == "" || in.Source == "" || in.Destination == "" {
			return ErrorResponse("iris:push_ref: task_id, source, and destination are required")
		}
		if _, err := verbs.Resolve(ctx, client, in.TaskID); err != nil {
			return ErrorResponse(fmt.Sprintf("iris:push_ref: %v", err))
		}
		opts := in.PushRefOptions
		key, _ := json.Marshal(opts)
		run := runs.Start(ctx, "iris_push_ref", in.TaskID, string(key), func(ctx context.Context) Response {
			result, err := verbs.PushRef(ctx, client, in.TaskID, opts)
			if err != nil {
				return ErrorResponse(fmt.Sprintf("iris:push_ref: %v", err))
			}
			body, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return ErrorResponse(fmt.Sprintf("iris:push_ref: encode result: %v", err))
			}
			return TextResponse(string(body))
		})
		return runs.Respond(ctx, run, ClampRunWait(in.WaitSeconds))
	})
}
