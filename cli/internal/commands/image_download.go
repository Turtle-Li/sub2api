package commands

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

const batchImageArchiveClientRequiredCode = "BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED"

func isBatchImageArchiveClientRequired(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) &&
		apiErr.StatusCode == http.StatusConflict &&
		strings.EqualFold(strings.TrimSpace(apiErr.Code), batchImageArchiveClientRequiredCode)
}

func downloadImageFromResultArchive(ctx context.Context, c *client.Client, jobID, itemID, outPath string) (int64, string, error) {
	raw, _, err := c.DoJSON(ctx, client.RequestOptions{
		Method: http.MethodGet,
		Path:   "/image/jobs/" + url.PathEscape(jobID) + "/result-files",
	})
	if err != nil {
		return 0, "", err
	}
	var listing struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &listing); err != nil {
		return 0, "", fmt.Errorf("decode result-files response: %w", err)
	}
	if len(listing.Data) == 0 {
		return 0, "", errors.New("result archive has no downloadable files")
	}

	tmpDir, err := os.MkdirTemp("", "ttapi-img-archive-*")
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	target := strings.TrimSpace(itemID)
	for i, fileEntry := range listing.Data {
		signedURL := strings.TrimSpace(fileEntry.URL)
		if signedURL == "" {
			continue
		}
		archivePath := filepath.Join(tmpDir, fmt.Sprintf("part-%d.jsonl", i))
		if _, _, err := c.DownloadExternalSignedURL(ctx, signedURL, archivePath); err != nil {
			return 0, "", err
		}
		imgBytes, mimeType, found, err := extractItemImageFromJSONL(archivePath, target)
		if err != nil {
			return 0, "", err
		}
		if !found {
			continue
		}
		if err := writeBytesAtomic(outPath, imgBytes); err != nil {
			return 0, "", err
		}
		return int64(len(imgBytes)), mimeType, nil
	}
	return 0, "", fmt.Errorf("item %q not found in result archive", target)
}

func extractItemImageFromJSONL(archivePath, targetID string) ([]byte, string, bool, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, "", false, err
	}
	defer func() { _ = f.Close() }()

	reader := bufio.NewReaderSize(f, 256*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, "", false, readErr
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			data, mime, ok, err := decodeArchiveRowImage(trimmed, targetID)
			if err != nil {
				return nil, "", false, err
			}
			if ok {
				return data, mime, true, nil
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return nil, "", false, nil
}

type archiveInlineData struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
	MimeAlt  string `json:"mime_type"`
}

type archivePart struct {
	Thought    bool               `json:"thought"`
	InlineData *archiveInlineData `json:"inlineData"`
	InlineAlt  *archiveInlineData `json:"inline_data"`
}

type archiveCandidate struct {
	Content struct {
		Parts []archivePart `json:"parts"`
	} `json:"content"`
}

type archiveRow struct {
	Key        string             `json:"key"`
	CustomID   string             `json:"custom_id"`
	Candidates []archiveCandidate `json:"candidates"`
	Response   struct {
		Candidates []archiveCandidate `json:"candidates"`
		Body       struct {
			Data []struct {
				B64JSON string `json:"b64_json"`
			} `json:"data"`
		} `json:"body"`
	} `json:"response"`
}

func decodeArchiveRowImage(raw []byte, targetID string) ([]byte, string, bool, error) {
	var row archiveRow
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, "", false, nil
	}
	rowID := strings.TrimSpace(row.Key)
	if rowID == "" {
		rowID = strings.TrimSpace(row.CustomID)
	}
	if rowID != targetID {
		return nil, "", false, nil
	}

	candidates := row.Response.Candidates
	if len(candidates) == 0 {
		candidates = row.Candidates
	}
	for _, cand := range candidates {
		for _, part := range cand.Content.Parts {
			if part.Thought {
				continue
			}
			inline := part.InlineData
			if inline == nil {
				inline = part.InlineAlt
			}
			if inline == nil || strings.TrimSpace(inline.Data) == "" {
				continue
			}
			decoded, err := decodeBase64Flexible(inline.Data)
			if err != nil {
				return nil, "", false, fmt.Errorf("decode archive image base64: %w", err)
			}
			mimeType := strings.TrimSpace(inline.MimeType)
			if mimeType == "" {
				mimeType = strings.TrimSpace(inline.MimeAlt)
			}
			if idx := strings.Index(mimeType, ";"); idx > 0 {
				mimeType = strings.TrimSpace(mimeType[:idx])
			}
			if mimeType == "" {
				mimeType = http.DetectContentType(decoded)
			}
			return decoded, strings.ToLower(mimeType), true, nil
		}
	}

	for _, item := range row.Response.Body.Data {
		if strings.TrimSpace(item.B64JSON) == "" {
			continue
		}
		decoded, err := decodeBase64Flexible(item.B64JSON)
		if err != nil {
			return nil, "", false, fmt.Errorf("decode archive b64_json: %w", err)
		}
		return decoded, strings.ToLower(http.DetectContentType(decoded)), true, nil
	}
	return nil, "", false, fmt.Errorf("item %q matched in result archive but contained no image data", targetID)
}

func decodeBase64Flexible(raw string) ([]byte, error) {
	cleaned := strings.TrimSpace(raw)
	if data, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return data, nil
	}
	return base64.RawStdEncoding.DecodeString(cleaned)
}
