package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Never trust a multipart filename or a client-supplied MIME type.
func voiceSampleMIME(b []byte) string {
	if len(b) < 12 {
		return ""
	}
	switch {
	case string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		return "audio/wav"
	case string(b[:4]) == "fLaC":
		return "audio/flac"
	case string(b[:4]) == "OggS" && b[4] == 0:
		return "audio/ogg"
	case string(b[:3]) == "ID3" && b[3] >= 2 && b[3] <= 4 || b[0] == 0xff && b[1]&0xe0 == 0xe0 && b[1]&6 != 0 && b[1]&24 != 8 && b[2]>>4 != 15 && b[2]&12 != 12:
		return "audio/mpeg"
	case string(b[4:8]) == "ftyp" && int64(binary.BigEndian.Uint32(b[:4])) <= int64(len(b)) && binary.BigEndian.Uint32(b[:4]) >= 16 && bytes.Equal(b[8:12], []byte("M4A ")):
		return "audio/mp4"
	}
	return ""
}

type cliVoiceInput struct {
	Model       string `json:"target_model"`
	Name        string `json:"name"`
	Language    string `json:"language"`
	Text        string `json:"text"`
	Scope       string `json:"scope,omitempty"`
	Sample      string `json:"-"`
	Description string `json:"-"`
	RequestID   string `json:"-"`
	Consent     bool   `json:"-"`
}

func parseCLIVoice(c *gin.Context, quote bool) (v cliVoiceInput, hash string, err error) {
	return parseVoiceEnrollment(c, quote, false)
}

func parseVoiceEnrollment(c *gin.Context, quote, web bool) (v cliVoiceInput, hash string, err error) {
	const maxBody = 16 << 20
	if c.Request.ContentLength > maxBody {
		return v, "", &http.MaxBytesError{Limit: maxBody}
	}
	var sample []byte
	if quote && c.ContentType() == "application/json" {
		if web {
			capacity := c.Request.ContentLength
			if capacity < 0 {
				capacity = maxBody
			}
			if err := httputil.ReserveRequestBodyMemory(c.Request.Context(), capacity); err != nil {
				return v, "", err
			}
		}
		d := json.NewDecoder(c.Request.Body)
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
			return v, "", service.ErrCustomVoiceInvalidRequest
		}
	} else {
		if c.ContentType() != "multipart/form-data" {
			return v, "", errors.New("multipart file required")
		}
		mr, e := c.Request.MultipartReader()
		if e != nil {
			return v, "", e
		}
		seen := map[string]bool{}
		for {
			p, e := mr.NextPart()
			if e == io.EOF {
				break
			}
			if e != nil {
				return v, "", e
			}
			name := p.FormName()
			if web && name == "preferred_name" {
				name = "name"
			}
			if !web && (name == "audio" || name == "sample") {
				name = "file"
			}
			if seen[name] {
				return v, "", service.ErrCustomVoiceInvalidRequest
			}
			seen[name] = true
			if name == "file" {
				if p.FileName() == "" {
					return v, "", service.ErrCustomVoiceInvalidRequest
				}
				capacity := int64(service.CustomVoiceMaxAudioBytes + 1)
				if c.Request.ContentLength >= 0 {
					capacity = min(capacity, c.Request.ContentLength+1)
				}
				if e = httputil.ReserveRequestBodyMemory(c.Request.Context(), capacity); e != nil {
					return v, "", e
				}
				sample = make([]byte, capacity)
				n, readErr := io.ReadFull(p, sample)
				if readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
					return v, "", service.ErrCustomVoiceInvalidRequest
				}
				sample = sample[:n]
				if len(sample) > service.CustomVoiceMaxAudioBytes || voiceSampleMIME(sample) == "" {
					return v, "", service.ErrCustomVoiceInvalidRequest
				}
				continue
			}
			if p.FileName() != "" {
				return v, "", service.ErrCustomVoiceInvalidRequest
			}
			b, e := io.ReadAll(io.LimitReader(p, 4097))
			if e != nil || len(b) > 4096 {
				return v, "", service.ErrCustomVoiceInvalidRequest
			}
			value := strings.TrimSpace(string(b))
			switch name {
			case "target_model":
				v.Model = value
			case "name":
				v.Name = value
			case "language":
				v.Language = value
			case "text":
				if web {
					return v, "", service.ErrCustomVoiceInvalidRequest
				}
				v.Text = value
			case "description", "request_id", "consent_confirmed":
				if !web {
					return v, "", service.ErrCustomVoiceInvalidRequest
				}
				switch name {
				case "description":
					v.Description = value
				case "request_id":
					v.RequestID = string(b)
				case "consent_confirmed":
					v.Consent = string(b) == "true"
				}
			case "scope":
				v.Scope = value
			case "provider":
				if value != "dashscope" {
					return v, "", service.ErrCustomVoiceInvalidRequest
				}
			default:
				return v, "", service.ErrCustomVoiceInvalidRequest
			}
		}
		// Multipart EOF may precede a chunked epilogue; the wire-size limiter
		// must see the entire request before it can be admitted.
		if _, e := io.Copy(io.Discard, c.Request.Body); e != nil {
			return v, "", e
		}
		if len(sample) == 0 && !quote {
			return v, "", service.ErrCustomVoiceInvalidRequest
		}
	}
	v.Scope = strings.ToLower(strings.TrimSpace(v.Scope))
	if v.Scope == "" {
		v.Scope = "auto"
	}
	if v.Scope != "auto" && v.Scope != "team" && v.Scope != "personal" {
		return v, "", service.ErrCustomVoiceInvalidRequest
	}
	if !service.IsDashScopeQwenTTSModel(v.Model) || len(v.Model) > 128 || len(v.Name) > 128 || len(v.Language) > 32 || len(v.Text) > 4096 {
		return v, "", service.ErrCustomVoiceInvalidRequest
	}
	var metadata any = v
	if web {
		metadata = struct {
			cliVoiceInput
			Description string
		}{v, v.Description}
	}
	meta, _ := json.Marshal(metadata)
	hash = cliHash(append(meta, cliHash(sample)...))
	if len(sample) > 0 && !quote {
		if err = httputil.ReserveRequestBodyMemory(c.Request.Context(), int64(2*base64.StdEncoding.EncodedLen(len(sample))+128)); err != nil {
			return v, "", err
		}
		v.Sample, err = service.EncodeCustomVoiceAudioBytes(sample, voiceSampleMIME(sample))
	}
	return
}
