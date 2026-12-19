package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	SupportGapTypeUnanswered    = "unanswered_gap"
	SupportGapTypeLowConfidence = "low_confidence"
	SupportGapTypeThumbsDown    = "thumbs_down"
	SupportGapTypeManual        = "manual"

	SupportGapStatusPending  = "pending"
	SupportGapStatusApproved = "approved"
	SupportGapStatusResolved = "resolved"
	SupportGapStatusIgnored  = "ignored"
)

var (
	ErrSupportGapInvalid  = errors.New("invalid support kb gap payload")
	ErrSupportGapNotFound = errors.New("support kb gap not found")

	supportGapKeyRe    = regexp.MustCompile(`(?i)\b(sk|pk|rk|ghp|gho|xoxb|tm)-[A-Za-z0-9_-]{12,}\b`)
	supportGapBearerRe = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._~+/-]{12,}`)
	supportGapJWTRe    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	supportGapEmailRe  = regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
	supportGapPhoneRe  = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
	supportGapSpaceRe  = regexp.MustCompile(`[\s\p{P}\p{S}]+`)
)

type SupportKBGapCitation struct {
	Title   string `json:"title"`
	Section string `json:"section,omitempty"`
	URL     string `json:"url"`
}

type SupportKBGap struct {
	ID               int64                  `json:"id"`
	KBID             string                 `json:"kb_id"`
	GapType          string                 `json:"gap_type"`
	Status           string                 `json:"status"`
	NormalizedHash   string                 `json:"normalized_hash"`
	UserQuery        string                 `json:"user_query"`
	AssistantReply   string                 `json:"assistant_reply"`
	FeedbackReason   string                 `json:"feedback_reason"`
	RetrievalSource  string                 `json:"retrieval_source"`
	TopScore         float64                `json:"top_score"`
	Citations        []SupportKBGapCitation `json:"citations"`
	HitCount         int                    `json:"hit_count"`
	SuggestedDocPath string                 `json:"suggested_doc_path"`
	SuggestedPatch   string                 `json:"suggested_patch"`
	AdminNote        string                 `json:"admin_note"`
	ReviewedBy       *int64                 `json:"reviewed_by,omitempty"`
	ReviewedAt       *time.Time             `json:"reviewed_at,omitempty"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

type SupportKBGapIngestInput struct {
	KBID            string                 `json:"kb_id"`
	GapType         string                 `json:"gap_type"`
	UserQuery       string                 `json:"user_query"`
	AssistantReply  string                 `json:"assistant_reply"`
	FeedbackReason  string                 `json:"feedback_reason"`
	RetrievalSource string                 `json:"retrieval_source"`
	TopScore        float64                `json:"top_score"`
	Citations       []SupportKBGapCitation `json:"citations"`
}

type SupportKBGapListFilter struct {
	KBID     string
	Status   string
	GapType  string
	Search   string
	Page     int
	PageSize int
}

type SupportKBGapCounts struct {
	Pending  int64 `json:"pending"`
	Approved int64 `json:"approved"`
	Resolved int64 `json:"resolved"`
	Ignored  int64 `json:"ignored"`
	Total    int64 `json:"total"`
}

type SupportKBGapListResult struct {
	Items    []SupportKBGap     `json:"items"`
	Total    int64              `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
	Counts   SupportKBGapCounts `json:"counts"`
}

type SupportKBGapReviewInput struct {
	Status           string  `json:"status"`
	SuggestedDocPath *string `json:"suggested_doc_path"`
	SuggestedPatch   *string `json:"suggested_patch"`
	AdminNote        *string `json:"admin_note"`
}

type SupportKBGapStore interface {
	IngestSupportKBGap(ctx context.Context, in SupportKBGapIngestInput) (*SupportKBGap, bool, error)
	ListSupportKBGaps(ctx context.Context, filter SupportKBGapListFilter) (*SupportKBGapListResult, error)
	ReviewSupportKBGap(ctx context.Context, id int64, actorID int64, in SupportKBGapReviewInput) (*SupportKBGap, error)
	DeleteSupportKBGap(ctx context.Context, id int64) error
}

func RedactSupportSensitiveText(input string, maxRunes int) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	s = supportGapKeyRe.ReplaceAllString(s, "$1-***REDACTED***")
	s = supportGapBearerRe.ReplaceAllString(s, "${1}***REDACTED***")
	s = supportGapJWTRe.ReplaceAllString(s, "***JWT_REDACTED***")
	s = supportGapEmailRe.ReplaceAllString(s, "***@***.***")
	s = supportGapPhoneRe.ReplaceAllString(s, "1**********")
	runes := []rune(s)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return s
}

func NormalizeSupportGapHash(query string) string {
	cleaned := strings.ToLower(strings.TrimSpace(query))
	cleaned = supportGapSpaceRe.ReplaceAllString(cleaned, "")
	if cleaned == "" {
		cleaned = strings.ToLower(strings.TrimSpace(query))
	}
	sum := sha256.Sum256([]byte(cleaned))
	return hex.EncodeToString(sum[:])
}

func IsValidSupportGapType(t string) bool {
	switch t {
	case SupportGapTypeUnanswered, SupportGapTypeLowConfidence, SupportGapTypeThumbsDown, SupportGapTypeManual:
		return true
	default:
		return false
	}
}

func IsValidSupportGapStatus(s string) bool {
	switch s {
	case SupportGapStatusPending, SupportGapStatusApproved, SupportGapStatusResolved, SupportGapStatusIgnored:
		return true
	default:
		return false
	}
}

func SanitizeSupportGapIngest(in SupportKBGapIngestInput) (SupportKBGapIngestInput, error) {
	kbID := strings.ToLower(strings.TrimSpace(in.KBID))
	if kbID == "" {
		kbID = "ttapi"
	}
	if len(kbID) > 64 {
		kbID = kbID[:64]
	}

	gapType := strings.TrimSpace(in.GapType)
	if gapType == "" {
		gapType = SupportGapTypeUnanswered
	}
	if !IsValidSupportGapType(gapType) {
		return SupportKBGapIngestInput{}, ErrSupportGapInvalid
	}

	userQuery := RedactSupportSensitiveText(in.UserQuery, 500)
	if userQuery == "" {
		return SupportKBGapIngestInput{}, ErrSupportGapInvalid
	}

	source := strings.TrimSpace(in.RetrievalSource)
	if source == "" {
		source = "local"
	}
	if len(source) > 32 {
		source = source[:32]
	}

	cits := in.Citations
	if len(cits) > 6 {
		cits = cits[:6]
	}
	sanitizedCits := make([]SupportKBGapCitation, 0, len(cits))
	for _, c := range cits {
		title := RedactSupportSensitiveText(c.Title, 120)
		urlStr := strings.TrimSpace(c.URL)
		if title == "" && urlStr == "" {
			continue
		}
		sanitizedCits = append(sanitizedCits, SupportKBGapCitation{
			Title:   title,
			Section: RedactSupportSensitiveText(c.Section, 120),
			URL:     urlStr,
		})
	}

	return SupportKBGapIngestInput{
		KBID:            kbID,
		GapType:         gapType,
		UserQuery:       userQuery,
		AssistantReply:  RedactSupportSensitiveText(in.AssistantReply, 1500),
		FeedbackReason:  RedactSupportSensitiveText(in.FeedbackReason, 220),
		RetrievalSource: source,
		TopScore:        in.TopScore,
		Citations:       sanitizedCits,
	}, nil
}
