package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/JoshuaLopez2000/vaquita-mx/services/api/internal/assistant"
	"github.com/JoshuaLopez2000/vaquita-mx/services/api/internal/groups"
)

const maxAssistantRequestBytes int64 = 8 << 20 // 8 MiB JSON body ceiling

type parseExpenseRequest struct {
	GroupID              string                   `json:"group_id"`
	Members              []assistant.RosterMember `json:"members"`
	SalarySplitAvailable bool                     `json:"salary_split_available"`
	Text                 string                   `json:"text"`
	ImageBase64          string                   `json:"image_base64"`
	ImageMIMEType        string                   `json:"image_mime_type"`
}

func configureAssistant() (*assistant.Service, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("ASSISTANT_PROVIDER")))
	geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	geminiModel := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))

	if provider == "" {
		if geminiKey != "" {
			provider = "gemini"
		} else {
			provider = "simulated"
		}
	}

	var analyzer assistant.Analyzer
	switch provider {
	case "simulated":
		analyzer = assistant.NewSimulatedAnalyzer()
	case "gemini":
		var err error
		analyzer, err = assistant.NewGeminiAnalyzer(geminiKey, geminiModel, nil)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported ASSISTANT_PROVIDER %q", provider)
	}
	return assistant.NewService(analyzer, assistant.NewRateLimiter(15, assistant.DefaultRateWindow)), nil
}

func (app application) assistantService() *assistant.Service {
	if app.assistant != nil {
		return app.assistant
	}
	return assistant.NewService(nil, nil)
}

func (app application) parseExpenseDraft(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(35 * time.Second))

	var input parseExpenseRequest
	if !decodeJSONLimit(w, r, &input, maxAssistantRequestBytes) {
		return
	}

	image, ok := decodeReceiptImage(w, input.ImageBase64, input.ImageMIMEType)
	if !ok {
		return
	}

	callerID := userID(r)
	groupID := strings.TrimSpace(input.GroupID)
	members := input.Members
	salaryAvailable := input.SalarySplitAvailable

	if groupID != "" && !strings.HasPrefix(groupID, "local_") {
		if app.groups == nil {
			writeAPIError(w, http.StatusNotFound, "resource_not_found", "group not found", nil)
			return
		}
		group, err := app.groups.Get(r.Context(), callerID, groupID)
		if errors.Is(err, groups.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "resource_not_found", "group not found", nil)
			return
		}
		if err != nil {
			serverError(w, "load group for assistant", err)
			return
		}
		members = make([]assistant.RosterMember, 0, len(group.Members))
		for _, member := range group.Members {
			if !member.Active {
				continue
			}
			members = append(members, assistant.RosterMember{
				ID:     member.ID,
				Name:   member.Name,
				IsSelf: member.UserID == callerID || member.ID == callerID,
			})
		}
		salaryAvailable = group.SalarySplitEnabled && group.SalarySplitAvailable
	}

	result, err := app.assistantService().ParseExpense(r.Context(), callerID, assistant.AnalyzeInput{
		Members:              members,
		SalarySplitAvailable: salaryAvailable,
		Text:                 input.Text,
		Image:                image,
	})
	switch {
	case errors.Is(err, assistant.ErrInvalidInput):
		writeAPIError(w, http.StatusUnprocessableEntity, "validation_failed", "provide text or a valid receipt image along with active group members", nil)
		return
	case errors.Is(err, assistant.ErrUnsupportedCurrency):
		writeAPIError(w, http.StatusUnprocessableEntity, "unsupported_currency", "only MXN expenses are supported", nil)
		return
	case errors.Is(err, assistant.ErrSettlementReceipt):
		writeAPIError(w, http.StatusUnprocessableEntity, "unsupported_settlement_receipt", "bank transfer receipts represent settlements rather than group expenses", nil)
		return
	case errors.Is(err, assistant.ErrUnparseable):
		writeAPIError(w, http.StatusUnprocessableEntity, "unparseable_expense", "could not identify a valid MXN expense amount", nil)
		return
	case errors.Is(err, assistant.ErrRateLimited):
		writeAPIError(w, http.StatusTooManyRequests, "rate_limited", "too many assistant requests; wait a moment and try again", nil)
		return
	case errors.Is(err, assistant.ErrProviderUnavailable):
		writeAPIError(w, http.StatusServiceUnavailable, "assistant_unavailable", "the expense assistant is temporarily unavailable", nil)
		return
	case err != nil:
		serverError(w, "parse expense draft", err)
		return
	}

	slog.Info(
		"assistant_parse",
		"correlation_id", correlationID(r),
		"provider", result.Provider,
		"has_image", image != nil,
		"ambiguity_count", len(result.Ambiguities),
	)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func decodeReceiptImage(w http.ResponseWriter, rawBase64, declaredMIME string) (*assistant.ImageInput, bool) {
	trimmed := strings.TrimSpace(rawBase64)
	if trimmed == "" {
		return nil, true
	}
	if comma := strings.IndexByte(trimmed, ','); comma >= 0 && strings.HasPrefix(trimmed[:comma], "data:") {
		trimmed = strings.TrimSpace(trimmed[comma+1:])
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			writeAPIError(w, http.StatusUnprocessableEntity, "invalid_image", "invalid base64 receipt image", map[string]string{"image_base64": "invalid"})
			return nil, false
		}
	}
	if len(decoded) == 0 || len(decoded) > assistant.MaxImageBytes {
		writeAPIError(w, http.StatusUnprocessableEntity, "invalid_image", "receipt image must be at most 4 MB", map[string]string{"image_base64": "size_limit_exceeded"})
		return nil, false
	}

	sniffed := http.DetectContentType(decoded)
	switch sniffed {
	case "image/jpeg", "image/png", "image/webp":
	default:
		writeAPIError(w, http.StatusUnprocessableEntity, "invalid_image", "receipt image must be JPEG, PNG, or WebP", map[string]string{"image_mime_type": "unsupported"})
		return nil, false
	}

	normalizedDeclared := strings.ToLower(strings.TrimSpace(declaredMIME))
	if normalizedDeclared == "image/jpg" {
		normalizedDeclared = "image/jpeg"
	}
	if normalizedDeclared != "" && normalizedDeclared != sniffed {
		writeAPIError(w, http.StatusUnprocessableEntity, "invalid_image", "declared image_mime_type does not match image contents", map[string]string{"image_mime_type": "mismatch"})
		return nil, false
	}

	return &assistant.ImageInput{
		Data:     decoded,
		MIMEType: sniffed,
	}, true
}
