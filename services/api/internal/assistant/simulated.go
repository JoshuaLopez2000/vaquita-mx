package assistant

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

var (
	simAmountWithSignRe = regexp.MustCompile(`(?i)(?:mx\$|\$)\s*(\d{1,3}(?:,\d{3})*(?:\.\d{1,2})?|\d+(?:[.,]\d{1,2})?)`)
	simAmountPesosRe    = regexp.MustCompile(`(?i)\b(\d{1,3}(?:,\d{3})*(?:\.\d{1,2})?|\d+(?:[.,]\d{1,2})?)\s*(?:pesos?|mxn)\b`)
	simHeadcountRe      = regexp.MustCompile(`(?i)\b(?:entre|between)\s+(\d{1,2})(?:\s+(?:personas?|amigos?|people))?\b`)
	simConceptRe        = regexp.MustCompile(`(?i)\b(?:en|de|por|for)\s+([a-záéíóúüñ0-9][a-záéíóúüñ0-9 ]{1,40}?)(?:\s+(?:entre|pero|sin|excepto|con|between|without|but)\b|[,.;]|$)`)
	simExcludedRe       = regexp.MustCompile(`(?i)(?:pero\s+([a-záéíóúüñ]+)\s+no\s+(?:paga|pone|puso|entra)|(?:sin|excepto|excluding|without)\s+([a-záéíóúüñ]+))`)
	simCurrencyRe       = regexp.MustCompile(`(?i)\b(usd|d[oó]lares?|eur|euros?)\b`)
	simSettlementRe     = regexp.MustCompile(`(?i)\b(spei|clave\s+de\s+rastreo|transferencia\s+bancaria|comprobante\s+de\s+transferencia|cep\s+banxico)\b`)
	simPastDateRe       = regexp.MustCompile(`(?i)\b(ayer|antier|anteayer|yesterday|la\s+semana\s+pasada)\b`)
)

// SimulatedAnalyzer provides deterministic, zero-network extraction for unit
// tests, CI, and local demo environments when GEMINI_API_KEY is not configured.
type SimulatedAnalyzer struct{}

func NewSimulatedAnalyzer() *SimulatedAnalyzer {
	return &SimulatedAnalyzer{}
}

func (s *SimulatedAnalyzer) Name() string {
	return "simulated"
}

func (s *SimulatedAnalyzer) Extract(_ context.Context, in AnalyzeInput) (RawExtraction, error) {
	text := strings.TrimSpace(in.Text)
	if simSettlementRe.MatchString(text) {
		return RawExtraction{DocumentKind: "settlement_receipt"}, nil
	}
	if match := simCurrencyRe.FindStringSubmatch(text); len(match) > 1 {
		cur := strings.ToUpper(match[1])
		if strings.HasPrefix(cur, "D") {
			cur = "USD"
		} else if strings.HasPrefix(cur, "E") {
			cur = "EUR"
		}
		return RawExtraction{
			DocumentKind:  "expense",
			Currency:      cur,
			AmountDecimal: "100",
			Description:   "Gasto",
			SplitMode:     "equal",
		}, nil
	}

	var amount string
	if m := simAmountWithSignRe.FindStringSubmatch(text); len(m) > 1 {
		amount = m[1]
	} else if m := simAmountPesosRe.FindStringSubmatch(text); len(m) > 1 {
		amount = m[1]
	}
	if amount == "" && in.Image != nil {
		amount = "360.00"
	}
	if amount == "" {
		return RawExtraction{DocumentKind: "unsupported"}, nil
	}

	description := "Gasto grupal"
	if m := simConceptRe.FindStringSubmatch(text); len(m) > 1 {
		candidate := strings.TrimSpace(m[1])
		if candidate != "" {
			description = candidate
		}
	} else if in.Image != nil && text == "" {
		description = "Ticket escaneado (demo)"
	}

	headcount := 0
	if m := simHeadcountRe.FindStringSubmatch(text); len(m) > 1 {
		if parsed, err := strconv.Atoi(m[1]); err == nil && parsed > 0 {
			headcount = parsed
		}
	}

	excluded := make([]string, 0)
	exclusionAmbiguous := false
	for _, m := range simExcludedRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 && m[1] != "" {
			excluded = append(excluded, m[1])
			exclusionAmbiguous = true
		} else if len(m) > 2 && m[2] != "" {
			excluded = append(excluded, m[2])
		}
	}

	dateNote := ""
	if m := simPastDateRe.FindStringSubmatch(text); len(m) > 1 {
		dateNote = strings.ToLower(m[1])
	}

	splitMode := "equal"
	lowerText := strings.ToLower(text)
	if strings.Contains(lowerText, "salario") || strings.Contains(lowerText, "sueldo") || strings.Contains(lowerText, "salary") {
		splitMode = "salary"
	}

	selfID := "self"
	for _, member := range in.Members {
		if member.IsSelf {
			selfID = member.ID
			break
		}
	}

	return RawExtraction{
		DocumentKind:       "expense",
		Currency:           "MXN",
		Description:        description,
		AmountDecimal:      amount,
		Payers:             []RawMemberAmount{{MemberRef: selfID}},
		SplitMode:          splitMode,
		IncludedMemberRefs: []string{},
		ExcludedMemberRefs: excluded,
		MentionedHeadcount: headcount,
		ExclusionAmbiguous: exclusionAmbiguous,
		ExactShares:        []RawMemberAmount{},
		PercentageShares:   []RawMemberPercentage{},
		DetectedDateNote:   dateNote,
	}, nil
}
