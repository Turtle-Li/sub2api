package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

func encodeOpenAIBatchOutputRef(out, fail string) string {
	if out != "" && !openAIBatchID.MatchString(out) || fail != "" && !openAIBatchID.MatchString(fail) {
		return ""
	}
	if fail == "" {
		return out
	}
	if out == "" {
		return "error:" + fail
	}
	return out + "|" + fail
}

func parseOpenAIBatchOutputRef(ref string) (string, string, bool) {
	if id, ok := strings.CutPrefix(ref, "error:"); ok && openAIBatchID.MatchString(id) {
		return "", id, true
	}
	out, fail, both := strings.Cut(ref, "|")
	if !openAIBatchID.MatchString(out) || both && !openAIBatchID.MatchString(fail) {
		return "", "", false
	}
	return out, fail, true
}

func (p *OpenAIBatchImageProvider) Get(ctx context.Context, j *BatchImageJob, a *Account) (*BatchProviderStatus, error) {
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return nil, err
	}
	b, err := p.client.GetBatch(ctx, cred, batchImageDerefString(j.ProviderJobName))
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errBatchIncompleteResponse
	}
	s := &BatchProviderStatus{RawState: b.Status, Done: true}
	switch b.Status {
	case "validating", "in_progress", "finalizing", "cancelling":
		s.InternalState = BatchProviderStateRunning
		s.Done = false
		s.SuggestedRequeueAfter = 30 * time.Second
		if age := time.Since(j.CreatedAt); age > time.Hour {
			s.SuggestedRequeueAfter = 5 * time.Minute
		} else if age >= 10*time.Minute {
			s.SuggestedRequeueAfter = 2 * time.Minute
		}
	case "completed", "expired", "cancelled":
		if b.OutputFileID != "" || b.ErrorFileID != "" {
			s.ProviderOutputRef = encodeOpenAIBatchOutputRef(b.OutputFileID, b.ErrorFileID)
			if s.ProviderOutputRef == "" {
				return nil, errBatchIncompleteResponse
			}
			s.InternalState = BatchProviderStateSucceeded
		} else if b.Status == "cancelled" {
			s.InternalState = BatchProviderStateCancelled
		} else if b.Status == "expired" {
			s.InternalState = BatchProviderStateExpired
		} else {
			s.InternalState = BatchProviderStateFailed
			s.ErrorCode = "EMPTY_IMAGE_OUTPUT"
		}
	case "failed":
		// Keep any validation report reachable for terminal retention cleanup.
		s.ProviderOutputRef = encodeOpenAIBatchOutputRef(b.OutputFileID, b.ErrorFileID)
		s.InternalState = BatchProviderStateFailed
		s.ErrorCode = "PROVIDER_BATCH_FAILED"
		s.ErrorMessage = "OpenAI batch failed."
		for i, e := range b.Errors.Data {
			if i == 0 {
				s.ErrorCode, s.ErrorMessage = openAIBatchFailure(&e)
			}
			text := strings.ToLower(e.Code + " " + e.Message)
			if strings.Contains(text, "model") && strings.Contains(text, "batch") &&
				(strings.Contains(text, "not supported") || strings.Contains(text, "unsupported") ||
					strings.Contains(text, "does not support") || strings.Contains(text, "not_support") ||
					strings.Contains(text, "cannot be used") || strings.Contains(text, "not available")) {
				openAIBatchUnsupported.Store(openAIBatchCapability{a.ID, strings.ToLower(resolveOpenAIBatchUpstreamModel(a, j.Model))}, time.Now().Add(30*time.Minute))
				s.ErrorCode = "BATCH_MODEL_UNSUPPORTED"
				s.ErrorMessage = "This model is unavailable for batch generation."
				break
			}
		}
	default:
		return nil, errBatchIncompleteResponse
	}
	return s, nil
}

func openAIBatchFailure(e *OpenAIBatchError) (string, string) {
	if e != nil {
		text := strings.ToLower(e.Code + " " + e.Type + " " + e.Message)
		switch {
		case strings.Contains(text, "moderation"), strings.Contains(text, "content_filter"), batchImageMapFailureCode(e.Code, e.Message) == "SAFETY_BLOCKED":
			return "SAFETY_BLOCKED", batchImageSafetyBlockedPublicMessage
		case strings.Contains(text, "batch_expired"):
			return "BATCH_EXPIRED", "The batch expired before this image was generated."
		case strings.Contains(text, "batch_cancel"):
			return "BATCH_CANCELLED", "The batch was cancelled."
		case strings.Contains(text, "rate_limit"), strings.Contains(text, "quota"):
			return "PROVIDER_RATE_LIMITED", "The image provider is rate limited."
		case strings.Contains(text, "invalid_request"):
			return "INVALID_ARGUMENT", "The image provider rejected the request."
		}
	}
	return "PROVIDER_ITEM_FAILED", "The image provider could not generate this image."
}

type openAIBatchResultLine struct {
	CustomID string            `json:"custom_id"`
	Error    *OpenAIBatchError `json:"error"`
	Response struct {
		StatusCode int `json:"status_code"`
		Body       struct {
			Error        *OpenAIBatchError `json:"error"`
			OutputFormat string            `json:"output_format"`
			Data         []struct {
				B64 string `json:"b64_json"`
			} `json:"data"`
		} `json:"body"`
	} `json:"response"`
}

func detectOpenAIBatchBase64ImageMime(b64 string) string {
	trimmed := strings.TrimSpace(b64)
	switch {
	case strings.HasPrefix(trimmed, "/9j/"):
		return "image/jpeg"
	case strings.HasPrefix(trimmed, "UklGR"):
		return "image/webp"
	case strings.HasPrefix(trimmed, "iVBORw"):
		return "image/png"
	default:
		return "image/png"
	}
}

func (l *openAIBatchResultLine) standardLine() ([]byte, error) {
	b := l.Response.Body
	if l.Error == nil && b.Error == nil && l.Response.StatusCode == 200 && len(b.Data) > 0 && strings.TrimSpace(b.Data[0].B64) != "" {
		mime := ""
		switch strings.ToLower(strings.TrimSpace(b.OutputFormat)) {
		case "png", "image/png":
			mime = "image/png"
		case "jpeg", "jpg", "image/jpeg", "image/jpg":
			mime = "image/jpeg"
		case "webp", "image/webp":
			mime = "image/webp"
		default:
			mime = detectOpenAIBatchBase64ImageMime(b.Data[0].B64)
		}
		return batchImageOpenAISuccessLine(l.CustomID, &OpenAIImageBatchItemResult{MimeType: mime, Base64Data: b.Data[0].B64})
	}
	e := l.Error
	if e == nil {
		e = b.Error
	}
	code, msg := openAIBatchFailure(e)
	return batchImageOpenAIFailureLine(l.CustomID, code, msg), nil
}

type openAIBatchStream struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (s *openAIBatchStream) Close() error { s.cancel(); return s.PipeReader.Close() }

func (p *OpenAIBatchImageProvider) OpenResult(ctx context.Context, j *BatchImageJob, a *Account) (io.ReadCloser, string, error) {
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return nil, "", err
	}
	out, fail, ok := parseOpenAIBatchOutputRef(batchImageDerefString(j.ProviderOutputRef))
	if !ok {
		return nil, "", ErrBatchImageProviderMissingResultRef
	}
	stream, cancel := context.WithCancel(ctx)
	r, w := io.Pipe()
	go func() {
		defer cancel()
		seen := make(map[string]struct{})
		for _, id := range []string{out, fail} {
			if id == "" {
				continue
			}
			if err := p.convertFile(stream, cred, id, seen, w); err != nil {
				_ = w.CloseWithError(batchImageDeliveryError("result_read", "RESULT_STREAM_READ_FAILED", err))
				return
			}
		}
		_ = w.Close()
	}()
	return &openAIBatchStream{r, cancel}, "application/jsonl", nil
}

func (p *OpenAIBatchImageProvider) convertFile(ctx context.Context, cred OpenAIBatchCredentials, id string, seen map[string]struct{}, w io.Writer) error {
	r, _, err := p.client.DownloadFileContent(ctx, cred, id)
	if err != nil {
		return err
	}
	if r == nil {
		return io.ErrUnexpectedEOF
	}
	defer func() { _ = r.Close() }()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), batchImageDownloadScannerMaxLineBytes)
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var l openAIBatchResultLine
		if json.Unmarshal(raw, &l) != nil || strings.TrimSpace(l.CustomID) == "" {
			return errBatchIncompleteResponse
		}
		if _, ok := seen[l.CustomID]; ok {
			continue
		}
		if len(seen) >= 50000 {
			return errBatchIncompleteResponse
		}
		seen[l.CustomID] = struct{}{}
		line, err := l.standardLine()
		if err != nil {
			return err
		}
		if _, err = w.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (p *OpenAIBatchImageProvider) Cancel(ctx context.Context, j *BatchImageJob, a *Account) error {
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return err
	}
	_, err = p.client.CancelBatch(ctx, cred, batchImageDerefString(j.ProviderJobName))
	return err
}

func (p *OpenAIBatchImageProvider) Cleanup(ctx context.Context, j *BatchImageJob, a *Account, target CleanupTarget) error {
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return err
	}
	var ids []string
	if target == CleanupTargetInput || target == CleanupTargetAll {
		if id := batchImageDerefString(j.ProviderInputRef); id != "" {
			if !openAIBatchID.MatchString(id) {
				return ErrBatchImageProviderUnsafeCleanupPath
			}
			ids = append(ids, id)
		}
	}
	if target == CleanupTargetOutput || target == CleanupTargetAll {
		if !IsTerminalBatchImageJobStatus(j.Status) {
			return ErrBatchImageOutputDeleteNotReady
		}
		if ref := batchImageDerefString(j.ProviderOutputRef); ref != "" {
			out, fail, ok := parseOpenAIBatchOutputRef(ref)
			if !ok {
				return ErrBatchImageProviderUnsafeCleanupPath
			}
			ids = append(ids, out, fail)
		}
	} else if target != CleanupTargetInput {
		return ErrUnsupportedCleanupTarget
	}
	var result error
	for _, id := range ids {
		if id != "" {
			result = errors.Join(result, p.client.DeleteFile(ctx, cred, id))
		}
	}
	return result
}

func (p *OpenAIBatchImageProvider) CleanupOrphanFiles(ctx context.Context, a *Account, active map[string]struct{}, now time.Time) (int, error) {
	cred, err := openAIBatchCredentials(a)
	if err != nil {
		return 0, err
	}
	files, err := p.client.ListFiles(ctx, cred, "batch")
	if err != nil {
		return 0, err
	}
	hours := p.cfg.BatchImage.OpenAIBatchOrphanFileRetentionHours
	if hours <= 0 {
		hours = 48
	}
	cutoff := now.Add(-time.Duration(hours) * time.Hour).Unix()
	prefix := "sub2api-" + p.cfg.BatchImage.OpenAIBatchEnvironment() + "-"
	n := 0
	for _, f := range files {
		if f.Purpose != "" && f.Purpose != "batch" || !strings.HasPrefix(f.Filename, prefix) || !strings.HasSuffix(f.Filename, "-input.jsonl") || f.CreatedAt <= 0 || f.CreatedAt >= cutoff || !openAIBatchID.MatchString(f.ID) {
			continue
		}
		// Generated batch IDs contain no hyphen. Never collect a sibling env such as prod-blue.
		name := strings.TrimSuffix(strings.TrimPrefix(f.Filename, prefix), "-input.jsonl")
		if name == "" || strings.Contains(name, "-") {
			continue
		}
		if _, ok := active[f.ID]; ok {
			continue
		}
		if err := p.client.DeleteFile(ctx, cred, f.ID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
