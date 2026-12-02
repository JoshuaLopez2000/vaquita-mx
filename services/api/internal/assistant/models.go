package assistant

import (
	"context"
	"errors"

	"github.com/JoshuaLopez2000/vaquita-mx/services/api/internal/groups"
)

const (
	MaxTextRunes  = 1000
	MaxImageBytes = 4 << 20 // 4 MiB
	MaxMembers    = 50

	// maxSafeCentavos matches Flutter web's exact integer range (2^53 - 1).
	maxSafeCentavos int64 = 9007199254740991
)

var (
	ErrInvalidInput        = errors.New("invalid assistant input")
	ErrUnsupportedCurrency = errors.New("unsupported currency; only MXN is supported")
	ErrSettlementReceipt   = errors.New("settlement receipts cannot be recorded as group expenses")
	ErrUnparseable         = errors.New("could not extract a valid expense from input")
	ErrProviderUnavailable = errors.New("assistant provider unavailable")
	ErrRateLimited         = errors.New("assistant rate limit exceeded")
)

// RosterMember describes an active group participant available for matching.
type RosterMember struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	IsSelf bool   `json:"is_self"`
}

// ImageInput holds validated in-memory receipt bytes. It is never persisted or logged.
type ImageInput struct {
	Data     []byte
	MIMEType string
}

// AnalyzeInput is the validated context passed to an Analyzer.
type AnalyzeInput struct {
	Members              []RosterMember
	SalarySplitAvailable bool
	Text                 string
	Image                *ImageInput
}

// RawMemberAmount is a non-authoritative decimal string extracted for a member reference.
type RawMemberAmount struct {
	MemberRef     string `json:"member_ref"`
	AmountDecimal string `json:"amount_decimal"`
}

// RawMemberPercentage is a non-authoritative percentage string extracted for a member reference.
type RawMemberPercentage struct {
	MemberRef         string `json:"member_ref"`
	PercentageDecimal string `json:"percentage_decimal"`
}

// RawExtraction is the untrusted semantic output from an Analyzer before Go's
// deterministic centavo parsing, roster matching, and invariant checks.
type RawExtraction struct {
	DocumentKind       string                `json:"document_kind"`
	Currency           string                `json:"currency"`
	Description        string                `json:"description"`
	AmountDecimal      string                `json:"amount_decimal"`
	Payers             []RawMemberAmount     `json:"payers"`
	SplitMode          string                `json:"split_mode"`
	IncludedMemberRefs []string              `json:"included_member_refs"`
	ExcludedMemberRefs []string              `json:"excluded_member_refs"`
	MentionedHeadcount int                   `json:"mentioned_headcount"`
	ExclusionAmbiguous bool                  `json:"exclusion_ambiguous"`
	ExactShares        []RawMemberAmount     `json:"exact_shares"`
	PercentageShares   []RawMemberPercentage `json:"percentage_shares"`
	DetectedDateNote   string                `json:"detected_date_note"`
	ExpenseLineCount   int                   `json:"expense_line_count"`
}

// DraftPayload mirrors groups.AddExpenseInput so the client can inspect, edit,
// and submit it through the standard idempotent expense mutation path.
type DraftPayload struct {
	Description      string                     `json:"description"`
	AmountCents      int64                      `json:"amount_cents"`
	PayerID          string                     `json:"payer_id"`
	Payers           []groups.ExpensePayer      `json:"payers"`
	ParticipantIDs   []string                   `json:"participant_ids"`
	SplitMode        string                     `json:"split_mode"`
	Shares           []groups.ExpenseShare      `json:"shares"`
	Percentages      []groups.ExpensePercentage `json:"percentages,omitempty"`
	SplitOverpayment bool                       `json:"split_overpayment"`
}

// Ambiguity surfaces an actionable warning or semantic ambiguity for UI review.
type Ambiguity struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ExpenseDraftResult is the validated, centavo-exact draft returned to the UI.
type ExpenseDraftResult struct {
	Provider           string           `json:"provider"`
	Confidence         string           `json:"confidence"`
	ExpenseDraft       DraftPayload     `json:"expense_draft"`
	PreviewSharesCents map[string]int64 `json:"preview_shares_cents"`
	Ambiguities        []Ambiguity      `json:"ambiguities"`
	UnmatchedNames     []string         `json:"unmatched_names"`
}

// Analyzer extracts semantic expense fields from free text and/or an in-memory receipt image.
type Analyzer interface {
	Name() string
	Extract(ctx context.Context, in AnalyzeInput) (RawExtraction, error)
}

// Service coordinates per-user rate limiting, semantic extraction, and deterministic normalization.
type Service struct {
	analyzer Analyzer
	limiter  *RateLimiter
}

func NewService(analyzer Analyzer, limiter *RateLimiter) *Service {
	if analyzer == nil {
		analyzer = NewSimulatedAnalyzer()
	}
	if limiter == nil {
		limiter = NewRateLimiter(15, DefaultRateWindow)
	}
	return &Service{analyzer: analyzer, limiter: limiter}
}

func (s *Service) ProviderName() string {
	return s.analyzer.Name()
}

func (s *Service) ParseExpense(ctx context.Context, userID string, in AnalyzeInput) (ExpenseDraftResult, error) {
	if err := validateAnalyzeInput(&in); err != nil {
		return ExpenseDraftResult{}, err
	}
	if userID != "" && !s.limiter.Allow(userID) {
		return ExpenseDraftResult{}, ErrRateLimited
	}
	raw, err := s.analyzer.Extract(ctx, in)
	if err != nil {
		return ExpenseDraftResult{}, err
	}
	return NormalizeDraft(s.analyzer.Name(), in, raw)
}
