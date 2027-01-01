package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
)

type OpenAIBatchCredentials struct{ APIKey, Organization, Project, ProxyURL string }

type OpenAIBatchFile struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	CreatedAt int64  `json:"created_at"`
	Purpose   string `json:"purpose"`
}

type OpenAIBatchCreateRequest struct {
	InputFileID      string            `json:"input_file_id"`
	Endpoint         string            `json:"endpoint"`
	CompletionWindow string            `json:"completion_window"`
	Metadata         map[string]string `json:"metadata"`
}

type OpenAIBatchError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

type OpenAIBatchObject struct {
	ID           string            `json:"id"`
	Status       string            `json:"status"`
	CreatedAt    int64             `json:"created_at"`
	InputFileID  string            `json:"input_file_id"`
	OutputFileID string            `json:"output_file_id"`
	ErrorFileID  string            `json:"error_file_id"`
	Metadata     map[string]string `json:"metadata"`
	Errors       struct {
		Data []OpenAIBatchError `json:"data"`
	} `json:"errors"`
}

type OpenAIBatchListResponse struct {
	Data    []OpenAIBatchObject `json:"data"`
	HasMore bool                `json:"has_more"`
	LastID  string              `json:"last_id"`
}

type OpenAIBatchClient interface {
	UploadBatchFile(context.Context, OpenAIBatchCredentials, string, io.Reader) (*OpenAIBatchFile, error)
	CreateBatch(context.Context, OpenAIBatchCredentials, OpenAIBatchCreateRequest) (*OpenAIBatchObject, error)
	GetBatch(context.Context, OpenAIBatchCredentials, string) (*OpenAIBatchObject, error)
	ListBatches(context.Context, OpenAIBatchCredentials, string, int) (*OpenAIBatchListResponse, error)
	CancelBatch(context.Context, OpenAIBatchCredentials, string) (*OpenAIBatchObject, error)
	DownloadFileContent(context.Context, OpenAIBatchCredentials, string) (io.ReadCloser, string, error)
	DeleteFile(context.Context, OpenAIBatchCredentials, string) error
	ListFiles(context.Context, OpenAIBatchCredentials, string) ([]OpenAIBatchFile, error)
}

func openAIBatchKeyFingerprint(c OpenAIBatchCredentials) string {
	k := c.APIKey
	sum := sha256.Sum256([]byte(k[max(0, len(k)-4):] + "|" + c.Organization + "|" + c.Project))
	return fmt.Sprintf("%x", sum[:6])
}

var openAIBatchID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var errBatchIncompleteResponse = errors.New("incomplete batch response")

type openAIBatchHTTPError int

func (e openAIBatchHTTPError) Error() string { return fmt.Sprintf("batch upstream HTTP %d", int(e)) }

// The production origin is fixed. Only an explicitly injected client can use a test origin.
type OpenAIBatchHTTPClient struct {
	baseURL string
	client  *http.Client
}

func NewOpenAIBatchHTTPClient(baseURL string, client *http.Client) *OpenAIBatchHTTPClient {
	if client == nil || baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	return &OpenAIBatchHTTPClient{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

func (c *OpenAIBatchHTTPClient) do(ctx context.Context, cred OpenAIBatchCredentials, method, path, contentType string, body io.Reader) (*http.Response, error) {
	client := c.client
	if client == nil {
		var err error
		client, err = httpclient.GetClient(httpclient.Options{ProxyURL: cred.ProxyURL, ResponseHeaderTimeout: 60 * time.Second})
		if err != nil {
			return nil, ErrBatchImageProviderUnsupportedAccount
		}
	}
	isolated := *client
	isolated.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/v1/"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cred.APIKey)
	if cred.Organization != "" {
		req.Header.Set("OpenAI-Organization", cred.Organization)
	}
	if cred.Project != "" {
		req.Header.Set("OpenAI-Project", cred.Project)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := isolated.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_ = res.Body.Close()
		return nil, openAIBatchHTTPError(res.StatusCode)
	}
	return res, nil
}

func (c *OpenAIBatchHTTPClient) jsonRequest(ctx context.Context, cred OpenAIBatchCredentials, method, path, typ string, body io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := c.do(ctx, cred, method, path, typ, body)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if out == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if json.Unmarshal(data, out) != nil {
		return errBatchIncompleteResponse
	}
	return nil
}

func (c *OpenAIBatchHTTPClient) UploadBatchFile(ctx context.Context, cred OpenAIBatchCredentials, filename string, r io.Reader) (*OpenAIBatchFile, error) {
	var header bytes.Buffer
	w := multipart.NewWriter(&header)
	if err := w.WriteField("purpose", "batch"); err != nil {
		return nil, err
	}
	if _, err := w.CreateFormFile("file", filename); err != nil {
		return nil, err
	}
	n := header.Len()
	if err := w.Close(); err != nil {
		return nil, err
	}
	body := io.MultiReader(bytes.NewReader(header.Bytes()[:n]), r, bytes.NewReader(header.Bytes()[n:]))
	var file OpenAIBatchFile
	err := c.jsonRequest(ctx, cred, "POST", "files", w.FormDataContentType(), body, &file)
	return &file, err
}

func (c *OpenAIBatchHTTPClient) CreateBatch(ctx context.Context, cred OpenAIBatchCredentials, q OpenAIBatchCreateRequest) (*OpenAIBatchObject, error) {
	data, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	var b OpenAIBatchObject
	err = c.jsonRequest(ctx, cred, "POST", "batches", "application/json", bytes.NewReader(data), &b)
	return &b, err
}

func (c *OpenAIBatchHTTPClient) GetBatch(ctx context.Context, cred OpenAIBatchCredentials, id string) (*OpenAIBatchObject, error) {
	if !openAIBatchID.MatchString(id) {
		return nil, ErrBatchImageProviderMissingJobName
	}
	var b OpenAIBatchObject
	err := c.jsonRequest(ctx, cred, "GET", "batches/"+id, "", nil, &b)
	return &b, err
}

func (c *OpenAIBatchHTTPClient) CancelBatch(ctx context.Context, cred OpenAIBatchCredentials, id string) (*OpenAIBatchObject, error) {
	if !openAIBatchID.MatchString(id) {
		return nil, ErrBatchImageProviderMissingJobName
	}
	var b OpenAIBatchObject
	err := c.jsonRequest(ctx, cred, "POST", "batches/"+id+"/cancel", "", nil, &b)
	return &b, err
}

func (c *OpenAIBatchHTTPClient) ListBatches(ctx context.Context, cred OpenAIBatchCredentials, after string, limit int) (*OpenAIBatchListResponse, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if after != "" {
		q.Set("after", after)
	}
	var page OpenAIBatchListResponse
	err := c.jsonRequest(ctx, cred, "GET", "batches?"+q.Encode(), "", nil, &page)
	if err == nil && page.Data == nil {
		return nil, errBatchIncompleteResponse
	}
	return &page, err
}

func (c *OpenAIBatchHTTPClient) DownloadFileContent(ctx context.Context, cred OpenAIBatchCredentials, id string) (io.ReadCloser, string, error) {
	if !openAIBatchID.MatchString(id) {
		return nil, "", ErrBatchImageProviderMissingResultRef
	}
	download, cancel := context.WithCancel(ctx)
	const stall = time.Minute
	timer := time.AfterFunc(stall, cancel)
	res, err := c.do(download, cred, "GET", "files/"+id+"/content", "", nil)
	if !timer.Stop() || err != nil {
		cancel()
		if res != nil {
			_ = res.Body.Close()
		}
		if err == nil {
			err = context.DeadlineExceeded
		}
		return nil, "", err
	}
	return &geminiResultStream{body: res.Body, cancel: cancel, timeout: stall}, "application/jsonl", nil
}

func (c *OpenAIBatchHTTPClient) DeleteFile(ctx context.Context, cred OpenAIBatchCredentials, id string) error {
	if !openAIBatchID.MatchString(id) {
		return ErrBatchImageProviderUnsafeCleanupPath
	}
	err := c.jsonRequest(ctx, cred, "DELETE", "files/"+id, "", nil, nil)
	if errors.Is(err, openAIBatchHTTPError(404)) {
		return nil
	}
	return err
}

func (c *OpenAIBatchHTTPClient) ListFiles(ctx context.Context, cred OpenAIBatchCredentials, purpose string) ([]OpenAIBatchFile, error) {
	q := url.Values{"purpose": {purpose}, "limit": {"1000"}}
	var files []OpenAIBatchFile
	for range 100 {
		var page struct {
			Data    []OpenAIBatchFile `json:"data"`
			HasMore bool              `json:"has_more"`
			LastID  string            `json:"last_id"`
		}
		if err := c.jsonRequest(ctx, cred, "GET", "files?"+q.Encode(), "", nil, &page); err != nil {
			return nil, err
		}
		files = append(files, page.Data...)
		if !page.HasMore {
			return files, nil
		}
		if page.LastID == "" || q.Get("after") == page.LastID {
			return nil, errBatchIncompleteResponse
		}
		q.Set("after", page.LastID)
	}
	return nil, errBatchIncompleteResponse
}
