package service

import (
	"context"
	"encoding/json"
	"strings"
)

func (a *dhAdapter) ai302(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	c := a.cfg
	base := strings.TrimRight(c.AI302BaseURL, "/") + "/ws/api/v3/"
	body := map[string]string{"video": r.VideoURL, "audio": r.AudioURL, "prompt": r.Prompt, "resolution": c.AI302Resolution}
	out, err := a.call(ctx, base+c.AI302Model, c.AI302APIKey, body, "")
	if err != nil {
		return nil, err
	}
	id := out.id
	if id == "" {
		return nil, a.failure("MISSING_JOB_ID", "")
	}
	record := r.onSubmission
	for {
		var reply struct {
			Code int `json:"code"`
			Data struct {
				ID            string   `json:"id"`
				Status        string   `json:"status"`
				Outputs       []string `json:"outputs"`
				ExecutionTime int64    `json:"executionTime"`
			} `json:"data"`
		}
		if json.Unmarshal(out.body, &reply) != nil || reply.Code != 0 && reply.Code != 200 || reply.Data.ID != "" && reply.Data.ID != id {
			return nil, a.failure("INVALID_RESPONSE", id)
		}
		switch reply.Data.Status {
		case "completed":
			if len(reply.Data.Outputs) == 0 || !dhMediaURL(reply.Data.Outputs[0]) {
				return nil, a.failure("INVALID_OUTPUT", id)
			}
			return &DigitalHumanResult{ExternalJobID: id, OutputURL: reply.Data.Outputs[0], InferMs: reply.Data.ExecutionTime}, nil
		case "created", "queued", "pending", "processing", "running", "":
			if record != nil {
				if record(a.name, id, "") != nil {
					return nil, a.failure("SUBMISSION_PERSIST_FAILED", id)
				}
				record = nil
			}
		default:
			return nil, a.failure("JOB_ERROR", id)
		}
		if err := a.wait(ctx, id, c.AI302PollIntervalMillis); err != nil {
			return nil, err
		}
		out, err = a.call(ctx, base+"predictions/"+id+"/result", c.AI302APIKey, nil, id)
		if err != nil {
			return nil, err
		}
	}
}
