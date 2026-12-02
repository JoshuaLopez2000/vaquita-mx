package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func sampleRoster() []RosterMember {
	return []RosterMember{
		{ID: "mem_me", Name: "Joshua", IsSelf: true},
		{ID: "mem_ana", Name: "Ana María"},
		{ID: "mem_beto", Name: "Beto"},
		{ID: "mem_luis", Name: "Luis Hernández"},
	}
}

func TestParsePesosToCentavos(t *testing.T) {
	cases := []struct {
		raw       string
		allowZero bool
		want      int64
		wantErr   bool
	}{
		{raw: "450", want: 45000},
		{raw: "$450.00", want: 45000},
		{raw: "MX$ 1,450.50", want: 145050},
		{raw: "1,200", want: 120000},
		{raw: "450,50", want: 45050},
		{raw: "0.05", want: 5},
		{raw: "0", allowZero: true, want: 0},
		{raw: "0", allowZero: false, wantErr: true},
		{raw: "-10", wantErr: true},
		{raw: "12.345", wantErr: true},
		{raw: "abc", wantErr: true},
	}
	for _, tc := range cases {
		got, err := ParsePesosToCentavos(tc.raw, tc.allowZero)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParsePesosToCentavos(%q) succeeded with %d, want error", tc.raw, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("ParsePesosToCentavos(%q) = (%d, %v), want (%d, nil)", tc.raw, got, err, tc.want)
		}
	}
}

func TestSimulatedTacosPromptWithExcludedMember(t *testing.T) {
	svc := NewService(NewSimulatedAnalyzer(), NewRateLimiter(10, time.Minute))
	res, err := svc.ParseExpense(context.Background(), "user_1", AnalyzeInput{
		Members: sampleRoster(),
		Text:    "Ayer gasté $450 en tacos entre 4 personas, pero Luis no paga",
	})
	if err != nil {
		t.Fatalf("ParseExpense failed: %v", err)
	}
	if res.ExpenseDraft.AmountCents != 45000 {
		t.Fatalf("AmountCents = %d, want 45000", res.ExpenseDraft.AmountCents)
	}
	if res.ExpenseDraft.Description != "Tacos" {
		t.Fatalf("Description = %q, want %q", res.ExpenseDraft.Description, "Tacos")
	}
	if res.ExpenseDraft.PayerID != "mem_me" {
		t.Fatalf("PayerID = %q, want mem_me", res.ExpenseDraft.PayerID)
	}
	wantParticipants := []string{"mem_me", "mem_ana", "mem_beto"}
	if len(res.ExpenseDraft.ParticipantIDs) != len(wantParticipants) {
		t.Fatalf("ParticipantIDs = %v, want %v", res.ExpenseDraft.ParticipantIDs, wantParticipants)
	}
	for idx, want := range wantParticipants {
		if res.ExpenseDraft.ParticipantIDs[idx] != want {
			t.Fatalf("ParticipantIDs[%d] = %q, want %q", idx, res.ExpenseDraft.ParticipantIDs[idx], want)
		}
		if res.PreviewSharesCents[want] != 15000 {
			t.Fatalf("PreviewSharesCents[%s] = %d, want 15000", want, res.PreviewSharesCents[want])
		}
	}
	hasExclusionWarning := false
	hasDateWarning := false
	for _, amb := range res.Ambiguities {
		if amb.Code == "excluded_member_interpretation" {
			hasExclusionWarning = true
		}
		if amb.Code == "detected_past_date" {
			hasDateWarning = true
		}
	}
	if !hasExclusionWarning {
		t.Fatalf("expected excluded_member_interpretation ambiguity, got %+v", res.Ambiguities)
	}
	if !hasDateWarning {
		t.Fatalf("expected detected_past_date ambiguity, got %+v", res.Ambiguities)
	}
}

func TestNormalizeHeadcountMismatchAndUnmatchedMember(t *testing.T) {
	roster := sampleRoster()[:3] // only 3 members
	res, err := NormalizeDraft("gemini", AnalyzeInput{
		Members: roster,
		Text:    "Gasté 400 entre 4 pero Sofía no paga",
	}, RawExtraction{
		DocumentKind:       "expense",
		Currency:           "MXN",
		Description:        "Cena",
		AmountDecimal:      "400",
		Payers:             []RawMemberAmount{{MemberRef: "yo"}},
		SplitMode:          "equal",
		ExcludedMemberRefs: []string{"Sofía"},
		MentionedHeadcount: 4,
		ExclusionAmbiguous: true,
	})
	if err != nil {
		t.Fatalf("NormalizeDraft failed: %v", err)
	}
	if len(res.UnmatchedNames) != 1 || res.UnmatchedNames[0] != "Sofía" {
		t.Fatalf("UnmatchedNames = %v, want [Sofía]", res.UnmatchedNames)
	}
	codes := map[string]bool{}
	for _, amb := range res.Ambiguities {
		codes[amb.Code] = true
	}
	if !codes["headcount_mismatch"] || !codes["unmatched_member_name"] {
		t.Fatalf("expected headcount_mismatch and unmatched_member_name, got %+v", res.Ambiguities)
	}
}

func TestNormalizePercentageAndRejections(t *testing.T) {
	roster := sampleRoster()[:3]
	res, err := NormalizeDraft("gemini", AnalyzeInput{
		Members: roster,
		Text:    "100 por porcentaje",
	}, RawExtraction{
		DocumentKind:  "expense",
		Currency:      "MXN",
		Description:   "Uber",
		AmountDecimal: "100.00",
		Payers:        []RawMemberAmount{{MemberRef: "mem_me"}},
		SplitMode:     "percentage",
		PercentageShares: []RawMemberPercentage{
			{MemberRef: "mem_me", PercentageDecimal: "33.34"},
			{MemberRef: "mem_ana", PercentageDecimal: "33.33"},
			{MemberRef: "mem_beto", PercentageDecimal: "33.33"},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeDraft percentage failed: %v", err)
	}
	if res.PreviewSharesCents["mem_me"] != 3334 ||
		res.PreviewSharesCents["mem_ana"] != 3333 ||
		res.PreviewSharesCents["mem_beto"] != 3333 {
		t.Fatalf("unexpected percentage preview: %+v", res.PreviewSharesCents)
	}

	_, err = NormalizeDraft("gemini", AnalyzeInput{Members: roster, Text: "SPEI"}, RawExtraction{
		DocumentKind: "settlement_receipt",
	})
	if !errors.Is(err, ErrSettlementReceipt) {
		t.Fatalf("got %v, want ErrSettlementReceipt", err)
	}

	_, err = NormalizeDraft("gemini", AnalyzeInput{Members: roster, Text: "50 USD"}, RawExtraction{
		DocumentKind:  "expense",
		Currency:      "USD",
		AmountDecimal: "50",
	})
	if !errors.Is(err, ErrUnsupportedCurrency) {
		t.Fatalf("got %v, want ErrUnsupportedCurrency", err)
	}
}

func TestGeminiAnalyzerHeaderAuthAndThoughtFiltering(t *testing.T) {
	const fakeKey = "unit-test-gemini-token"
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.String(), fakeKey) || r.URL.RawQuery != "" {
				t.Fatalf("API key or unexpected query leaked into URL: %s", r.URL.String())
			}
			if got := r.Header.Get("x-goog-api-key"); got != fakeKey {
				t.Fatalf("x-goog-api-key = %q, want %q", got, fakeKey)
			}
			var reqBody geminiRequest
			if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
				t.Fatalf("decode gemini request: %v", err)
			}
			if len(reqBody.Contents) != 1 || len(reqBody.Contents[0].Parts) != 2 {
				t.Fatalf("expected text + inline image parts, got %+v", reqBody.Contents)
			}
			if reqBody.GenerationConfig.ThinkingConfig == nil ||
				reqBody.GenerationConfig.ThinkingConfig.ThinkingLevel != "minimal" {
				t.Fatalf("expected minimal thinking config, got %+v", reqBody.GenerationConfig.ThinkingConfig)
			}
			extractionJSON := `{"document_kind":"expense","currency":"MXN","description":"Taquería El Pastor","amount_decimal":"450.00","payers":[{"member_ref":"mem_me","amount_decimal":"450.00"}],"split_mode":"equal","included_member_refs":[],"excluded_member_refs":["Luis"],"mentioned_headcount":4,"exclusion_ambiguous":true,"exact_shares":[],"percentage_shares":[],"detected_date_note":""}`
			respPayload := map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"parts": []map[string]any{
								{"thought": true, "text": "reasoning step"},
								{"text": extractionJSON},
							},
						},
					},
				},
			}
			encoded, _ := json.Marshal(respPayload)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(encoded)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	analyzer, err := NewGeminiAnalyzer(fakeKey, DefaultGeminiModel, client)
	if err != nil {
		t.Fatalf("NewGeminiAnalyzer: %v", err)
	}
	svc := NewService(analyzer, NewRateLimiter(2, time.Minute))
	in := AnalyzeInput{
		Members: sampleRoster(),
		Text:    "Ticket de los tacos pero Luis no paga",
		Image:   &ImageInput{Data: []byte{0xFF, 0xD8, 0xFF, 0xE0}, MIMEType: "image/jpeg"},
	}
	got, err := svc.ParseExpense(context.Background(), "usr_abc", in)
	if err != nil {
		t.Fatalf("ParseExpense with GeminiAnalyzer: %v", err)
	}
	if got.Provider != "gemini" || got.ExpenseDraft.AmountCents != 45000 {
		t.Fatalf("unexpected draft: %+v", got)
	}
	if _, err := svc.ParseExpense(context.Background(), "usr_abc", in); err != nil {
		t.Fatalf("second request within rate limit failed: %v", err)
	}
	if _, err := svc.ParseExpense(context.Background(), "usr_abc", in); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("third request got %v, want ErrRateLimited", err)
	}
}

func TestNormalizeDraftFlagsCombinedExpenses(t *testing.T) {
	res, err := NormalizeDraft("gemini", AnalyzeInput{
		Members: sampleRoster(),
		Text:    "tacos 200, uber 150 y cafe 80",
	}, RawExtraction{
		DocumentKind:     "expense",
		Currency:         "MXN",
		Description:      "Tacos, uber y cafe",
		AmountDecimal:    "430",
		SplitMode:        "equal",
		ExpenseLineCount: 3,
	})
	if err != nil {
		t.Fatalf("NormalizeDraft: %v", err)
	}
	if res.ExpenseDraft.AmountCents != 43000 {
		t.Fatalf("AmountCents = %d, want 43000", res.ExpenseDraft.AmountCents)
	}
	found := false
	for _, ambiguity := range res.Ambiguities {
		if ambiguity.Code == "multiple_expenses_combined" {
			found = true
			if !strings.Contains(ambiguity.Message, "3 gastos") ||
				!strings.Contains(ambiguity.Message, "$430.00") {
				t.Fatalf("unexpected message: %q", ambiguity.Message)
			}
		}
	}
	if !found {
		t.Fatalf("expected multiple_expenses_combined ambiguity, got %+v", res.Ambiguities)
	}
}

func TestNormalizeDraftInfersParticipantsFromPayers(t *testing.T) {
	roster := sampleRoster()
	payers := []RawMemberAmount{
		{MemberRef: "mem_me", AmountDecimal: "300"},
		{MemberRef: "mem_ana", AmountDecimal: "300"},
		{MemberRef: "mem_luis", AmountDecimal: "300"},
	}
	res, err := NormalizeDraft("gemini", AnalyzeInput{
		Members: roster,
		Text:    "La cena costo 900: yo puse 300, Ana 300 y Luis 300",
	}, RawExtraction{
		DocumentKind:     "expense",
		Currency:         "MXN",
		Description:      "Cena",
		AmountDecimal:    "900",
		SplitMode:        "equal",
		ExpenseLineCount: 1,
		Payers:           payers,
	})
	if err != nil {
		t.Fatalf("NormalizeDraft: %v", err)
	}
	if got := strings.Join(res.ExpenseDraft.ParticipantIDs, ","); got != "mem_me,mem_ana,mem_luis" {
		t.Fatalf("ParticipantIDs = %q, want mem_me,mem_ana,mem_luis", got)
	}
	if _, ok := res.PreviewSharesCents["mem_beto"]; ok {
		t.Fatalf("unmentioned non-payer was included: %+v", res.PreviewSharesCents)
	}

	// An explicit headcount means other participants exist, so keep the full roster.
	withHeadcount, err := NormalizeDraft("gemini", AnalyzeInput{
		Members: roster,
		Text:    "La cena costo 900: yo puse 300, Ana 300 y Luis 300, eramos 4",
	}, RawExtraction{
		DocumentKind:       "expense",
		Currency:           "MXN",
		Description:        "Cena",
		AmountDecimal:      "900",
		SplitMode:          "equal",
		ExpenseLineCount:   1,
		Payers:             payers,
		MentionedHeadcount: 4,
	})
	if err != nil {
		t.Fatalf("NormalizeDraft with headcount: %v", err)
	}
	if got := len(withHeadcount.ExpenseDraft.ParticipantIDs); got != 4 {
		t.Fatalf("participants with headcount = %d, want 4", got)
	}
}

func TestNormalizeDraftIgnoresCurrentDayDateNote(t *testing.T) {
	raw := RawExtraction{
		DocumentKind:     "expense",
		Currency:         "MXN",
		Description:      "Tacos",
		AmountDecimal:    "430",
		SplitMode:        "equal",
		DetectedDateNote: "Hoy",
		ExpenseLineCount: 1,
	}
	res, err := NormalizeDraft("gemini", AnalyzeInput{Members: sampleRoster(), Text: "hoy tacos 430"}, raw)
	if err != nil {
		t.Fatalf("NormalizeDraft: %v", err)
	}
	for _, ambiguity := range res.Ambiguities {
		if ambiguity.Code == "detected_past_date" {
			t.Fatalf("current-day reference was flagged: %+v", ambiguity)
		}
	}

	raw.DetectedDateNote = "ayer"
	res, err = NormalizeDraft("gemini", AnalyzeInput{Members: sampleRoster(), Text: "ayer tacos 430"}, raw)
	if err != nil {
		t.Fatalf("NormalizeDraft with past date: %v", err)
	}
	found := false
	for _, ambiguity := range res.Ambiguities {
		if ambiguity.Code == "detected_past_date" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected detected_past_date ambiguity for a past reference")
	}
}

func TestThinkingConfigForModel(t *testing.T) {
	for _, model := range []string{
		"gemini-3.5-flash-lite",
		"gemini-4-carbon",
		"gemini-flash-lite-latest",
	} {
		got := thinkingConfigFor(model)
		if got == nil || got.ThinkingLevel != "minimal" {
			t.Fatalf("thinkingConfigFor(%q) = %+v, want minimal", model, got)
		}
	}
	for _, model := range []string{"gemini-2.5-pro", "gemma-4-31b-it"} {
		if got := thinkingConfigFor(model); got != nil {
			t.Fatalf("thinkingConfigFor(%q) = %+v, want nil", model, got)
		}
	}
}
