package commands

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMultipartStreamReplayLengthAndMixedParts(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "音频.wav")
	mask := filepath.Join(dir, "private.MASK")
	for path, data := range map[string]string{audio: "sample audio data", mask: "image data"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fields := map[string]string{"title": "example", "idempotency_key": "k"}
	req, err := multipartRequest("/test", fields, multipartFile{field: "file", path: audio, audioMIME: true}, toolUploadFile("mask", mask))
	if err != nil {
		t.Fatal(err)
	}
	if req.Body != nil || req.BodyFactory == nil {
		t.Fatal("expected only a stream factory")
	}
	mediaType, params, err := mime.ParseMediaType(req.ContentType)
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		t.Fatalf("content type %s: %v", req.ContentType, err)
	}
	fields["title"] = "changed"
	var first []byte
	for attempt := range 2 {
		body, err := req.BodyFactory()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(body)
		if closeErr := body.Close(); err != nil || closeErr != nil {
			t.Fatalf("read=%v close=%v", err, closeErr)
		}
		if int64(len(raw)) != req.ContentLength {
			t.Fatalf("encoded %d bytes, advertised %d", len(raw), req.ContentLength)
		}
		if attempt == 0 {
			first = raw
		} else if !bytes.Equal(first, raw) {
			t.Fatal("retry changed the multipart body")
		}
		form, err := multipart.NewReader(bytes.NewReader(raw), params["boundary"]).ReadForm(4096)
		if err != nil {
			t.Fatal(err)
		}
		defer form.RemoveAll()
		if form.Value["title"][0] != "example" || form.Value["idempotency_key"][0] != "k" ||
			form.File["mask"][0].Filename != "mask.mask" || form.File["file"][0].Filename != "音频.wav" || form.File["file"][0].Header.Get("Content-Type") != "audio/wav" {
			t.Fatalf("wrong form %+v", form)
		}
		for name, want := range map[string]string{"mask": "image data", "file": "sample audio data"} {
			f, err := form.File[name][0].Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(f)
			_ = f.Close()
			if err != nil || string(data) != want {
				t.Fatalf("field %s data=%q err=%v", name, data, err)
			}
		}
	}
	if err := os.WriteFile(mask, []byte("replaced after validation"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := req.BodyFactory(); err == nil {
		t.Fatal("replayed modified input")
	}
}

func TestMultipartStreamLargeFileEarlyCloseJoinsWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.mp4")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	const size = 128 << 20
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	req, err := multipartRequest("/test", nil, toolUploadFile("file", path))
	if err != nil || req.ContentLength <= size || req.ContentLength > size+1024 || len(req.Body) > 0 {
		t.Fatalf("length=%d err=%v", req.ContentLength, err)
	}
	for i := range 5 {
		reader, err := req.BodyFactory()
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if _, err := io.CopyN(io.Discard, reader, 1024); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error, 1)
		go func() { done <- reader.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("writer blocked after reader closed")
		}
		select {
		case <-reader.(*multipartStream).done:
		default:
			t.Fatal("writer still running")
		}
	}
	if err := os.Truncate(path, size+1); err != nil {
		t.Fatal(err)
	}
	if _, err := multipartRequest("/test", nil, toolUploadFile("file", path)); err == nil || !strings.Contains(err.Error(), "128 MiB") {
		t.Fatalf("unexpected size result %v", err)
	}
}

func TestMultipartStreamPreflightAndTruncation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clip")
	for _, invalid := range []string{path, dir} {
		if _, err := multipartRequest("/test", nil, toolUploadFile("file", invalid)); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
	if err := os.WriteFile(path, []byte("source bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	req, err := multipartRequest("/test", nil, toolUploadFile("file", path))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := req.BodyFactory()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	// The producer is blocked writing the first header until we read the pipe.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, reader); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short read: %v", err)
	}
}
