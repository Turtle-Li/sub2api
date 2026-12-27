package commands

import (
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

type multipartFile struct {
	field, path, filename string
	maxBytes              int64
	audioMIME             bool
	info                  os.FileInfo
	contentType           string
}

func toolUploadFile(field, path string) multipartFile {
	return multipartFile{field: field, path: path, filename: field + strings.ToLower(filepath.Ext(path)), maxBytes: 128 << 20}
}

func (f *multipartFile) inspect() error {
	info, err := os.Stat(f.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || f.maxBytes > 0 && info.Size() > f.maxBytes {
		if f.maxBytes > 0 {
			return fmt.Errorf("invalid --%s: expected a nonempty regular file up to %d MiB", f.field, f.maxBytes>>20)
		}
		return fmt.Errorf("invalid --%s: expected a nonempty regular file", f.field)
	}
	file, err := os.Open(f.path)
	if err != nil {
		return err
	}
	defer file.Close()
	f.info = info
	if f.filename == "" {
		f.filename = filepath.Base(f.path)
	}
	if strings.ContainsAny(f.filename, "\r\n") {
		return fmt.Errorf("invalid --%s filename", f.field)
	}
	if f.audioMIME {
		prefix, err := io.ReadAll(io.LimitReader(file, 512))
		if err != nil {
			return err
		}
		f.contentType = detectAudioUploadMIME(f.filename, prefix)
	}
	return nil
}

func (f multipartFile) open() (*os.File, error) {
	file, err := os.Open(f.path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && (!os.SameFile(info, f.info) || info.Size() != f.info.Size() || !info.ModTime().Equal(f.info.ModTime())) {
		err = fmt.Errorf("upload file %q changed since validation", f.path)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (f multipartFile) part(w *multipart.Writer) (io.Writer, error) {
	if f.contentType == "" {
		return w.CreateFormFile(f.field, f.filename)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": f.field, "filename": f.filename}))
	header.Set("Content-Type", f.contentType)
	return w.CreatePart(header)
}

type multipartSize int64

func (n *multipartSize) Write(p []byte) (int, error) {
	*n += multipartSize(len(p))
	return len(p), nil
}

type multipartStream struct {
	*io.PipeReader
	done <-chan struct{}
}

func (r *multipartStream) Close() error {
	err := r.PipeReader.Close()
	<-r.done // Reader cancellation unblocks the writer even before the first read.
	return err
}

// Keep the boundary, field order and file identities stable across a 401.
// The sizing pass emits only the envelope and never reads file contents.
func multipartRequest(path string, fields map[string]string, files ...multipartFile) (client.RequestOptions, error) {
	var opts client.RequestOptions
	files = slices.Clone(files)
	for i := range files {
		if err := files[i].inspect(); err != nil {
			return opts, err
		}
	}
	fields = maps.Clone(fields)
	keys := slices.Sorted(maps.Keys(fields))
	write := func(w *multipart.Writer, opened []*os.File) error {
		for _, key := range keys {
			if err := w.WriteField(key, fields[key]); err != nil {
				return err
			}
		}
		for i, file := range files {
			part, err := file.part(w)
			if err != nil {
				return err
			}
			if opened != nil {
				if _, err = io.CopyN(part, opened[i], file.info.Size()); err != nil {
					if err == io.EOF {
						return io.ErrUnexpectedEOF
					}
					return err
				}
			}
		}
		return w.Close()
	}
	var framing multipartSize
	template := multipart.NewWriter(&framing)
	if err := write(template, nil); err != nil {
		return opts, err
	}
	size := int64(framing)
	for _, file := range files {
		if file.info.Size() > math.MaxInt64-size {
			return opts, fmt.Errorf("multipart request too large")
		}
		size += file.info.Size()
	}
	boundary := template.Boundary()
	opts = client.RequestOptions{Method: http.MethodPost, Path: path, ContentType: template.FormDataContentType(), ContentLength: size}
	opts.BodyFactory = func() (io.ReadCloser, error) {
		opened := make([]*os.File, 0, len(files))
		closeFiles := func() {
			for _, f := range opened {
				_ = f.Close()
			}
		}
		for _, file := range files {
			f, err := file.open()
			if err != nil {
				closeFiles()
				return nil, err
			}
			opened = append(opened, f)
		}
		pr, pw := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer closeFiles()
			w := multipart.NewWriter(pw)
			err := w.SetBoundary(boundary)
			if err == nil {
				err = write(w, opened)
			}
			_ = pw.CloseWithError(err)
		}()
		return &multipartStream{PipeReader: pr, done: done}, nil
	}
	return opts, nil
}
