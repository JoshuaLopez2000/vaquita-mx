package assistant

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JoshuaLopez2000/vaquita-mx/services/api/internal/groups"
)

func validateAnalyzeInput(in *AnalyzeInput) error {
	in.Text = strings.TrimSpace(in.Text)
	if utf8.RuneCountInString(in.Text) > MaxTextRunes {
		return ErrInvalidInput
	}
	if in.Image != nil {
		if len(in.Image.Data) == 0 || len(in.Image.Data) > MaxImageBytes {
			return ErrInvalidInput
		}
		switch in.Image.MIMEType {
		case "image/jpeg", "image/png", "image/webp":
		default:
			return ErrInvalidInput
		}
	}
	if in.Text == "" && in.Image == nil {
		return ErrInvalidInput
	}
	if len(in.Members) == 0 || len(in.Members) > MaxMembers {
		return ErrInvalidInput
	}
	seenIDs := make(map[string]struct{}, len(in.Members))
	selfCount := 0
	for idx := range in.Members {
		id := strings.TrimSpace(in.Members[idx].ID)
		name := strings.TrimSpace(in.Members[idx].Name)
		if id == "" || len(id) > 128 || name == "" || utf8.RuneCountInString(name) > 120 {
			return ErrInvalidInput
		}
		if _, duplicate := seenIDs[id]; duplicate {
			return ErrInvalidInput
		}
		seenIDs[id] = struct{}{}
		in.Members[idx].ID = id
		in.Members[idx].Name = name
		if in.Members[idx].IsSelf {
			selfCount++
		}
	}
	if selfCount > 1 {
		return ErrInvalidInput
	}
	if selfCount == 0 {
		in.Members[0].IsSelf = true
	}
	return nil
}

// ParsePesosToCentavos parses a fixed-point MXN string (up to 2 decimal places)
// into exact integer centavos without floating-point arithmetic.
func ParsePesosToCentavos(raw string, allowZero bool) (int64, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return 0, ErrInvalidInput
	}
	upper := strings.ToUpper(cleaned)
	for _, token := range []string{"MXN", "MX$", "PESOS", "PESO", "MN", "M.N.", "$"} {
		upper = strings.ReplaceAll(upper, token, "")
	}
	cleaned = strings.TrimSpace(upper)
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	if cleaned == "" || strings.HasPrefix(cleaned, "-") || strings.HasPrefix(cleaned, "+") {
		return 0, ErrInvalidInput
	}

	// Normalize thousand separators vs decimal comma:
	// - "1,450.50" or "1,450" -> thousand separator commas stripped ("1450.50", "1450")
	// - "450,50" or "450,5" -> unambiguous decimal comma ("450.50", "450.5")
	if strings.Contains(cleaned, ".") && strings.Contains(cleaned, ",") {
		cleaned = strings.ReplaceAll(cleaned, ",", "")
	} else if strings.Count(cleaned, ",") == 1 {
		parts := strings.SplitN(cleaned, ",", 2)
		if len(parts[1]) == 1 || len(parts[1]) == 2 {
			cleaned = parts[0] + "." + parts[1]
		} else if len(parts[1]) == 3 && len(parts[0]) >= 1 && len(parts[0]) <= 3 {
			cleaned = parts[0] + parts[1]
		} else {
			return 0, ErrInvalidInput
		}
	} else if strings.Count(cleaned, ",") > 1 {
		parts := strings.Split(cleaned, ",")
		for idx, part := range parts {
			if idx == 0 {
				if len(part) < 1 || len(part) > 3 {
					return 0, ErrInvalidInput
				}
			} else if len(part) != 3 {
				return 0, ErrInvalidInput
			}
		}
		cleaned = strings.Join(parts, "")
	}

	if strings.Count(cleaned, ".") > 1 {
		return 0, ErrInvalidInput
	}
	wholeStr := cleaned
	fracStr := "00"
	if dot := strings.IndexByte(cleaned, '.'); dot >= 0 {
		wholeStr = cleaned[:dot]
		rawFrac := cleaned[dot+1:]
		if len(rawFrac) > 2 {
			return 0, ErrInvalidInput
		}
		if wholeStr == "" && rawFrac == "" {
			return 0, ErrInvalidInput
		}
		if wholeStr == "" {
			wholeStr = "0"
		}
		fracStr = rawFrac + strings.Repeat("0", 2-len(rawFrac))
	}
	if !allDigits(wholeStr) || !allDigits(fracStr) {
		return 0, ErrInvalidInput
	}

	whole := new(big.Int)
	if _, ok := whole.SetString(wholeStr, 10); !ok {
		return 0, ErrInvalidInput
	}
	frac := new(big.Int)
	if _, ok := frac.SetString(fracStr, 10); !ok {
		return 0, ErrInvalidInput
	}

	total := new(big.Int).Mul(whole, big.NewInt(100))
	total.Add(total, frac)
	if !total.IsInt64() {
		return 0, ErrInvalidInput
	}
	cents := total.Int64()
	if cents > maxSafeCentavos {
		return 0, ErrInvalidInput
	}
	if cents == 0 && !allowZero {
		return 0, ErrInvalidInput
	}
	if cents < 0 {
		return 0, ErrInvalidInput
	}
	return cents, nil
}

// ParsePercentageBps parses a percentage string with up to 2 decimal places into
// integer basis points (100 bps = 1.00%, 10000 bps = 100.00%).
func ParsePercentageBps(raw string) (int, error) {
	cleaned := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "%"))
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	if strings.Count(cleaned, ",") == 1 && !strings.Contains(cleaned, ".") {
		cleaned = strings.ReplaceAll(cleaned, ",", ".")
	}
	if cleaned == "" || strings.Count(cleaned, ".") > 1 {
		return 0, ErrInvalidInput
	}
	wholeStr := cleaned
	fracStr := "00"
	if dot := strings.IndexByte(cleaned, '.'); dot >= 0 {
		wholeStr = cleaned[:dot]
		rawFrac := cleaned[dot+1:]
		if len(rawFrac) == 0 || len(rawFrac) > 2 || wholeStr == "" {
			return 0, ErrInvalidInput
		}
		fracStr = rawFrac + strings.Repeat("0", 2-len(rawFrac))
	}
	if !allDigits(wholeStr) || !allDigits(fracStr) {
		return 0, ErrInvalidInput
	}
	whole := new(big.Int)
	frac := new(big.Int)
	if _, ok := whole.SetString(wholeStr, 10); !ok || !whole.IsInt64() {
		return 0, ErrInvalidInput
	}
	if _, ok := frac.SetString(fracStr, 10); !ok || !frac.IsInt64() {
		return 0, ErrInvalidInput
	}
	if whole.Int64() > 100 {
		return 0, ErrInvalidInput
	}
	bps := int(whole.Int64()*100 + frac.Int64())
	if bps <= 0 || bps > groups.PercentageBasisPointsTotal {
		return 0, ErrInvalidInput
	}
	return bps, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// NormalizeDraft validates and converts untrusted RawExtraction data into an
// authoritative, centavo-exact ExpenseDraftResult.
func NormalizeDraft(provider string, in AnalyzeInput, raw RawExtraction) (ExpenseDraftResult, error) {
	kind := strings.ToLower(strings.TrimSpace(raw.DocumentKind))
	switch kind {
	case "", "expense":
	case "settlement_receipt", "settlement", "transfer":
		return ExpenseDraftResult{}, ErrSettlementReceipt
	default:
		return ExpenseDraftResult{}, ErrUnparseable
	}

	currency := strings.ToUpper(strings.TrimSpace(raw.Currency))
	switch currency {
	case "", "MXN", "MX$", "$", "PESOS", "PESO", "MN":
	default:
		return ExpenseDraftResult{}, ErrUnsupportedCurrency
	}

	amountCents, err := ParsePesosToCentavos(raw.AmountDecimal, false)
	if err != nil {
		return ExpenseDraftResult{}, ErrUnparseable
	}

	roster := newRosterMatcher(in.Members)
	ambiguities := make([]Ambiguity, 0)
	unmatchedSet := make(map[string]struct{})
	unmatchedList := make([]string, 0)

	recordUnmatched := func(label string) {
		trimmed := strings.TrimSpace(label)
		if trimmed == "" {
			return
		}
		folded := foldText(trimmed)
		if _, exists := unmatchedSet[folded]; exists {
			return
		}
		unmatchedSet[folded] = struct{}{}
		unmatchedList = append(unmatchedList, trimmed)
	}
	addedCodes := make(map[string]struct{})
	addAmbiguity := func(code, message string) {
		key := code + "|" + message
		if _, exists := addedCodes[key]; exists {
			return
		}
		addedCodes[key] = struct{}{}
		ambiguities = append(ambiguities, Ambiguity{Code: code, Message: message})
	}

	resolveRef := func(ref string) (string, bool) {
		memberID, status := roster.resolve(ref)
		switch status {
		case matchUnique:
			return memberID, true
		case matchAmbiguous:
			addAmbiguity(
				"ambiguous_member_name",
				fmt.Sprintf("Hay más de un miembro que coincide con %q; verifica la selección.", strings.TrimSpace(ref)),
			)
			return "", false
		default:
			recordUnmatched(ref)
			return "", false
		}
	}

	description := cleanDescription(raw.Description)

	// 1. Resolve payers deterministically.
	payers := resolvePayers(raw.Payers, amountCents, roster.selfID, resolveRef, addAmbiguity)
	payerID := payers[0].MemberID
	paidTotal := int64(0)
	for _, payer := range payers {
		paidTotal += payer.AmountCents
	}

	// 2. Resolve participants in canonical group member order.
	excludedSet := make(map[string]struct{})
	excludedNames := make([]string, 0)
	for _, ref := range raw.ExcludedMemberRefs {
		if id, ok := resolveRef(ref); ok {
			if _, exists := excludedSet[id]; !exists {
				excludedSet[id] = struct{}{}
				excludedNames = append(excludedNames, roster.nameByID[id])
			}
		}
	}

	includedSet := make(map[string]struct{})
	for _, ref := range raw.IncludedMemberRefs {
		if id, ok := resolveRef(ref); ok {
			includedSet[id] = struct{}{}
		}
	}

	participantIDs := make([]string, 0, len(in.Members))
	for _, member := range in.Members {
		if _, excluded := excludedSet[member.ID]; excluded {
			continue
		}
		if len(includedSet) > 0 {
			if _, included := includedSet[member.ID]; !included {
				continue
			}
		}
		participantIDs = append(participantIDs, member.ID)
	}

	// When several people paid the full amount and nobody else was named, the
	// payers are the participants. Without this, "yo puse 300, Ana 300 y Luis
	// 300" would split the expense across every active group member.
	if len(includedSet) == 0 && len(excludedSet) == 0 &&
		raw.MentionedHeadcount == 0 && len(payers) > 1 && paidTotal == amountCents {
		payerSet := make(map[string]struct{}, len(payers))
		for _, payer := range payers {
			payerSet[payer.MemberID] = struct{}{}
		}
		inferred := make([]string, 0, len(payerSet))
		for _, member := range in.Members {
			if _, ok := payerSet[member.ID]; ok {
				inferred = append(inferred, member.ID)
			}
		}
		if len(inferred) > 0 {
			participantIDs = inferred
		}
	}

	if len(participantIDs) == 0 {
		participantIDs = []string{payerID}
		addAmbiguity(
			"all_members_excluded",
			"La descripción excluía a todos los miembros; se dejó al pagador como participante para que puedas ajustarlo.",
		)
	}

	// 3. Check semantic headcount and exclusion ambiguities (e.g., "entre 4 personas, pero Luis no paga").
	if len(excludedNames) > 0 {
		joined := strings.Join(excludedNames, ", ")
		if raw.ExclusionAmbiguous || raw.MentionedHeadcount > len(participantIDs) {
			addAmbiguity(
				"excluded_member_interpretation",
				fmt.Sprintf(
					"Se excluyó a %s del reparto (%d participante(s)). Si sí consumió y aún debe su parte, actívalo antes de guardar.",
					joined,
					len(participantIDs),
				),
			)
		}
	}
	if raw.MentionedHeadcount > 0 {
		if raw.MentionedHeadcount > len(in.Members) {
			addAmbiguity(
				"headcount_mismatch",
				fmt.Sprintf(
					"Se mencionaron %d personas, pero el grupo tiene %d miembro(s) activo(s).",
					raw.MentionedHeadcount,
					len(in.Members),
				),
			)
		} else if len(excludedNames) == 0 && raw.MentionedHeadcount != len(participantIDs) {
			addAmbiguity(
				"headcount_mismatch",
				fmt.Sprintf(
					"Se mencionaron %d personas y el grupo seleccionó %d participante(s); revisa quiénes participan.",
					raw.MentionedHeadcount,
					len(participantIDs),
				),
			)
		}
	}

	if len(unmatchedList) > 0 {
		addAmbiguity(
			"unmatched_member_name",
			fmt.Sprintf(
				"No se encontró en este grupo a: %s.",
				strings.Join(unmatchedList, ", "),
			),
		)
	}

	if note := strings.TrimSpace(raw.DetectedDateNote); note != "" && !isCurrentDayReference(note) {
		addAmbiguity(
			"detected_past_date",
			fmt.Sprintf(
				"Se detectó una referencia temporal (%q); el gasto se registrará con la fecha y hora actuales en el historial inmutable.",
				note,
			),
		)
	}

	if raw.ExpenseLineCount > 1 {
		addAmbiguity(
			"multiple_expenses_combined",
			fmt.Sprintf(
				"Detecté %d gastos distintos y los combiné en un solo gasto de %s. Si necesitas verlos por separado en el historial, captúralos uno por uno.",
				raw.ExpenseLineCount,
				formatCentavos(amountCents),
			),
		)
	}

	// 4. Resolve split mode and compute deterministic centavo preview.
	splitMode := strings.ToLower(strings.TrimSpace(raw.SplitMode))
	switch splitMode {
	case "equal", "exact", "percentage", "salary":
	default:
		splitMode = "equal"
	}

	var explicitShares []groups.ExpenseShare
	var explicitPercentages []groups.ExpensePercentage
	var preview map[string]int64

	switch splitMode {
	case "salary":
		if !in.SalarySplitAvailable {
			splitMode = "equal"
			addAmbiguity(
				"salary_split_unavailable",
				"La división por salario no está activa en este grupo; se preseleccionó partes iguales.",
			)
		}
	case "percentage":
		percentages, pctPreview, ok := buildPercentageSplit(
			amountCents,
			paidTotal,
			participantIDs,
			raw.PercentageShares,
			resolveRef,
		)
		if !ok {
			splitMode = "equal"
			explicitPercentages = nil
			addAmbiguity(
				"percentage_shares_mismatch",
				"Los porcentajes extraídos no sumaron 100.00% entre los participantes; se preseleccionó partes iguales.",
			)
		} else {
			explicitPercentages = percentages
			preview = pctPreview
		}
	case "exact":
		shares, exactPreview, adjustedParticipantIDs, ok := buildExactSplit(
			amountCents,
			paidTotal,
			in.Members,
			participantIDs,
			raw.ExactShares,
			resolveRef,
		)
		if !ok {
			splitMode = "equal"
			explicitShares = nil
			addAmbiguity(
				"exact_shares_mismatch",
				"Los montos individuales extraídos no cuadraron con el total del gasto; se preseleccionó partes iguales.",
			)
		} else {
			participantIDs = adjustedParticipantIDs
			explicitShares = shares
			preview = exactPreview
		}
	}

	if splitMode == "equal" || (splitMode == "salary" && preview == nil) {
		preview = equalSharesMap(paidTotal, participantIDs)
	}
	if explicitShares == nil {
		explicitShares = []groups.ExpenseShare{}
	}

	confidence := "high"
	if len(ambiguities) > 0 || len(unmatchedList) > 0 {
		confidence = "medium"
	}

	return ExpenseDraftResult{
		Provider:   provider,
		Confidence: confidence,
		ExpenseDraft: DraftPayload{
			Description:      description,
			AmountCents:      amountCents,
			PayerID:          payerID,
			Payers:           payers,
			ParticipantIDs:   participantIDs,
			SplitMode:        splitMode,
			Shares:           explicitShares,
			Percentages:      explicitPercentages,
			SplitOverpayment: true,
		},
		PreviewSharesCents: preview,
		Ambiguities:        ambiguities,
		UnmatchedNames:     unmatchedList,
	}, nil
}

func formatCentavos(cents int64) string {
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}

func isCurrentDayReference(note string) bool {
	switch foldText(note) {
	case "hoy", "today", "ahora", "esta manana", "esta tarde", "esta noche":
		return true
	default:
		return false
	}
}

func cleanDescription(raw string) string {
	trimmed := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if trimmed == "" {
		return "Gasto grupal"
	}
	runes := []rune(trimmed)
	if len(runes) > 120 {
		trimmed = strings.TrimSpace(string(runes[:120]))
	}
	first, size := utf8.DecodeRuneInString(trimmed)
	if first != utf8.RuneError && unicode.IsLower(first) {
		trimmed = string(unicode.ToUpper(first)) + trimmed[size:]
	}
	return trimmed
}

func resolvePayers(
	rawPayers []RawMemberAmount,
	amountCents int64,
	selfID string,
	resolveRef func(string) (string, bool),
	addAmbiguity func(string, string),
) []groups.ExpensePayer {
	if len(rawPayers) == 0 {
		return []groups.ExpensePayer{{MemberID: selfID, AmountCents: amountCents}}
	}

	type payerAcc struct {
		id     string
		amount int64
		hasAmt bool
	}
	ordered := make([]payerAcc, 0, len(rawPayers))
	indexByID := make(map[string]int, len(rawPayers))

	for _, entry := range rawPayers {
		ref := strings.TrimSpace(entry.MemberRef)
		id := selfID
		if ref != "" {
			resolved, ok := resolveRef(ref)
			if !ok {
				continue
			}
			id = resolved
		}
		var parsed int64
		hasAmt := false
		if strings.TrimSpace(entry.AmountDecimal) != "" {
			if cents, err := ParsePesosToCentavos(entry.AmountDecimal, false); err == nil {
				parsed = cents
				hasAmt = true
			}
		}
		if idx, exists := indexByID[id]; exists {
			ordered[idx].amount += parsed
			ordered[idx].hasAmt = ordered[idx].hasAmt || hasAmt
		} else {
			indexByID[id] = len(ordered)
			ordered = append(ordered, payerAcc{id: id, amount: parsed, hasAmt: hasAmt})
		}
	}

	if len(ordered) == 0 {
		return []groups.ExpensePayer{{MemberID: selfID, AmountCents: amountCents}}
	}
	if len(ordered) == 1 && (!ordered[0].hasAmt || ordered[0].amount <= 0) {
		return []groups.ExpensePayer{{MemberID: ordered[0].id, AmountCents: amountCents}}
	}

	sum := int64(0)
	allPositive := true
	for _, item := range ordered {
		if !item.hasAmt || item.amount <= 0 || sum > maxSafeCentavos-item.amount {
			allPositive = false
			break
		}
		sum += item.amount
	}
	if !allPositive || sum < amountCents {
		addAmbiguity(
			"payer_amounts_adjusted",
			"Los aportes de pago no cubrían exactamente el total; verifica quién pagó antes de guardar.",
		)
		return []groups.ExpensePayer{{MemberID: ordered[0].id, AmountCents: amountCents}}
	}

	out := make([]groups.ExpensePayer, 0, len(ordered))
	for _, item := range ordered {
		out = append(out, groups.ExpensePayer{MemberID: item.id, AmountCents: item.amount})
	}
	return out
}

func equalSharesMap(totalCents int64, participantIDs []string) map[string]int64 {
	out := make(map[string]int64, len(participantIDs))
	if totalCents <= 0 || len(participantIDs) == 0 {
		return out
	}
	count := int64(len(participantIDs))
	base := totalCents / count
	remainder := totalCents % count
	for idx, id := range participantIDs {
		extra := int64(0)
		if int64(idx) < remainder {
			extra = 1
		}
		out[id] = base + extra
	}
	return out
}

func percentageSharesMap(totalCents int64, participantIDs []string, bpsByMember map[string]int) (map[string]int64, bool) {
	if totalCents <= 0 || len(participantIDs) == 0 || len(bpsByMember) != len(participantIDs) {
		return nil, false
	}
	totalBps := 0
	for _, id := range participantIDs {
		bps := bpsByMember[id]
		if bps <= 0 || bps > groups.PercentageBasisPointsTotal {
			return nil, false
		}
		totalBps += bps
	}
	if totalBps != groups.PercentageBasisPointsTotal {
		return nil, false
	}

	type rank struct {
		index     int
		memberID  string
		remainder int64
	}
	denom := big.NewInt(groups.PercentageBasisPointsTotal)
	totalBig := big.NewInt(totalCents)
	shares := make(map[string]int64, len(participantIDs))
	ranks := make([]rank, 0, len(participantIDs))
	var used int64

	for idx, id := range participantIDs {
		product := new(big.Int).Mul(totalBig, big.NewInt(int64(bpsByMember[id])))
		quotient, rem := new(big.Int), new(big.Int)
		quotient.QuoRem(product, denom, rem)
		q := quotient.Int64()
		shares[id] = q
		used += q
		ranks = append(ranks, rank{index: idx, memberID: id, remainder: rem.Int64()})
	}

	leftover := totalCents - used
	if leftover < 0 || leftover > int64(len(participantIDs)) {
		return nil, false
	}
	if leftover > 0 {
		sort.Slice(ranks, func(i, j int) bool {
			if ranks[i].remainder != ranks[j].remainder {
				return ranks[i].remainder > ranks[j].remainder
			}
			return ranks[i].index < ranks[j].index
		})
		for i := int64(0); i < leftover; i++ {
			shares[ranks[i].memberID]++
		}
	}
	return shares, true
}

func buildPercentageSplit(
	amountCents int64,
	paidAmountCents int64,
	participantIDs []string,
	rawPercentages []RawMemberPercentage,
	resolveRef func(string) (string, bool),
) ([]groups.ExpensePercentage, map[string]int64, bool) {
	if len(rawPercentages) == 0 {
		return nil, nil, false
	}
	bpsByID := make(map[string]int, len(rawPercentages))
	for _, item := range rawPercentages {
		id, ok := resolveRef(item.MemberRef)
		if !ok {
			return nil, nil, false
		}
		bps, err := ParsePercentageBps(item.PercentageDecimal)
		if err != nil {
			return nil, nil, false
		}
		if _, dup := bpsByID[id]; dup {
			return nil, nil, false
		}
		bpsByID[id] = bps
	}
	consumption, ok := percentageSharesMap(amountCents, participantIDs, bpsByID)
	if !ok {
		return nil, nil, false
	}
	finalPreview := consumption
	if paidAmountCents > amountCents {
		extra, ok := percentageSharesMap(paidAmountCents-amountCents, participantIDs, bpsByID)
		if !ok {
			return nil, nil, false
		}
		finalPreview = make(map[string]int64, len(participantIDs))
		for _, id := range participantIDs {
			finalPreview[id] = consumption[id] + extra[id]
		}
	}
	ordered := make([]groups.ExpensePercentage, 0, len(participantIDs))
	for _, id := range participantIDs {
		ordered = append(ordered, groups.ExpensePercentage{
			MemberID:      id,
			PercentageBps: bpsByID[id],
		})
	}
	return ordered, finalPreview, true
}

func buildExactSplit(
	amountCents int64,
	paidAmountCents int64,
	roster []RosterMember,
	participantIDs []string,
	rawShares []RawMemberAmount,
	resolveRef func(string) (string, bool),
) ([]groups.ExpenseShare, map[string]int64, []string, bool) {
	if len(rawShares) == 0 {
		return nil, nil, nil, false
	}
	centsByID := make(map[string]int64, len(rawShares))
	sum := int64(0)
	for _, item := range rawShares {
		id, ok := resolveRef(item.MemberRef)
		if !ok {
			return nil, nil, nil, false
		}
		cents, err := ParsePesosToCentavos(item.AmountDecimal, true)
		if err != nil || cents > maxSafeCentavos-sum {
			return nil, nil, nil, false
		}
		centsByID[id] += cents
		sum += cents
	}
	if sum != amountCents {
		return nil, nil, nil, false
	}

	participantSet := make(map[string]struct{}, len(participantIDs))
	for _, id := range participantIDs {
		participantSet[id] = struct{}{}
	}
	for id := range centsByID {
		participantSet[id] = struct{}{}
	}
	finalParticipants := make([]string, 0, len(participantSet))
	for _, member := range roster {
		if _, exists := participantSet[member.ID]; exists {
			finalParticipants = append(finalParticipants, member.ID)
		}
	}

	shares := make([]groups.ExpenseShare, 0, len(finalParticipants))
	preview := make(map[string]int64, len(finalParticipants))
	for _, id := range finalParticipants {
		val := centsByID[id]
		shares = append(shares, groups.ExpenseShare{MemberID: id, AmountCents: val})
		preview[id] = val
	}
	if paidAmountCents > amountCents {
		// Overpayment is distributed proportionally by consumption by the server;
		// keep consumption preview conservative when paid == amount, or add equal fallback.
		extra := paidAmountCents - amountCents
		denom := big.NewInt(amountCents)
		extraBig := big.NewInt(extra)
		type remRank struct {
			idx int
			id  string
			rem int64
		}
		ranks := make([]remRank, 0, len(finalParticipants))
		used := int64(0)
		for idx, id := range finalParticipants {
			prod := new(big.Int).Mul(extraBig, big.NewInt(centsByID[id]))
			q, r := new(big.Int), new(big.Int)
			q.QuoRem(prod, denom, r)
			qv := q.Int64()
			preview[id] += qv
			used += qv
			ranks = append(ranks, remRank{idx: idx, id: id, rem: r.Int64()})
		}
		left := extra - used
		sort.Slice(ranks, func(i, j int) bool {
			if ranks[i].rem != ranks[j].rem {
				return ranks[i].rem > ranks[j].rem
			}
			return ranks[i].idx < ranks[j].idx
		})
		for i := int64(0); i < left; i++ {
			preview[ranks[i].id]++
		}
	}
	return shares, preview, finalParticipants, true
}

type matchStatus int

const (
	matchNone matchStatus = iota
	matchUnique
	matchAmbiguous
)

type rosterMatcher struct {
	members  []RosterMember
	selfID   string
	byID     map[string]string
	nameByID map[string]string
	byFull   map[string][]string
	byToken  map[string][]string
}

func newRosterMatcher(members []RosterMember) rosterMatcher {
	m := rosterMatcher{
		members:  members,
		byID:     make(map[string]string, len(members)),
		nameByID: make(map[string]string, len(members)),
		byFull:   make(map[string][]string, len(members)),
		byToken:  make(map[string][]string, len(members)*2),
	}
	for _, member := range members {
		if member.IsSelf {
			m.selfID = member.ID
		}
		m.byID[member.ID] = member.ID
		m.nameByID[member.ID] = member.Name
		folded := foldText(member.Name)
		if folded != "" {
			m.byFull[folded] = appendUnique(m.byFull[folded], member.ID)
			for _, token := range strings.Fields(folded) {
				if len(token) >= 2 {
					m.byToken[token] = appendUnique(m.byToken[token], member.ID)
				}
			}
		}
	}
	if m.selfID == "" && len(members) > 0 {
		m.selfID = members[0].ID
	}
	return m
}

func (m rosterMatcher) resolve(ref string) (string, matchStatus) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "", matchNone
	}
	if id, ok := m.byID[trimmed]; ok {
		return id, matchUnique
	}
	folded := foldText(trimmed)
	switch folded {
	case "self", "yo", "mi", "me", "tu", "you", "current_user", "caller":
		return m.selfID, matchUnique
	}
	if matches := m.byFull[folded]; len(matches) == 1 {
		return matches[0], matchUnique
	} else if len(matches) > 1 {
		return "", matchAmbiguous
	}
	if matches := m.byToken[folded]; len(matches) == 1 {
		return matches[0], matchUnique
	} else if len(matches) > 1 {
		return "", matchAmbiguous
	}
	return "", matchNone
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func foldText(input string) string {
	var b strings.Builder
	b.Grow(len(input))
	prevSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(input)) {
		switch r {
		case 'á', 'à', 'ä', 'â':
			r = 'a'
		case 'é', 'è', 'ë', 'ê':
			r = 'e'
		case 'í', 'ì', 'ï', 'î':
			r = 'i'
		case 'ó', 'ò', 'ö', 'ô':
			r = 'o'
		case 'ú', 'ù', 'ü', 'û':
			r = 'u'
		case 'ñ':
			r = 'n'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}
