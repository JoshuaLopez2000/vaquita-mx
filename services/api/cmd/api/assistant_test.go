package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JoshuaLopez2000/vaquita-mx/services/api/internal/assistant"
)

func TestAssistantRouteRequiresAuthentication(t *testing.T) {
	app := application{}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/expenses/parse", strings.NewReader(`{"text":"$100 tacos"}`))
	res := httptest.NewRecorder()

	app.routes("*").ServeHTTP(res, req)

	if res.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusUnauthorized)
	}
}

func TestParseExpenseDraftLocalMembersAndSafeLogging(t *testing.T) {
	previous := slog.Default()
	var logBuf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	app := application{
		assistant: assistant.NewService(assistant.NewSimulatedAnalyzer(), assistant.NewRateLimiter(10, time.Minute)),
	}

	body := `{
		"group_id": "local_group_1",
		"members": [
			{"id": "local_me", "name": "Joshua", "is_self": true},
			{"id": "local_ana", "name": "Ana", "is_self": false},
			{"id": "local_beto", "name": "Beto", "is_self": false},
			{"id": "local_luis", "name": "Luis", "is_self": false}
		],
		"text": "Ayer gasté $450 en tacos entre 4 personas, pero Luis no paga"
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/expenses/parse", strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), userIDKey{}, "user_test_1"))
	res := httptest.NewRecorder()

	correlationIDs(http.HandlerFunc(app.parseExpenseDraft)).ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", res.Code, res.Body.String())
	}

	var parsed assistant.ExpenseDraftResult
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if parsed.ExpenseDraft.AmountCents != 45000 {
		t.Fatalf("AmountCents = %d, want 45000", parsed.ExpenseDraft.AmountCents)
	}
	if len(parsed.ExpenseDraft.ParticipantIDs) != 3 {
		t.Fatalf("ParticipantIDs = %v, want 3 participants", parsed.ExpenseDraft.ParticipantIDs)
	}

	logged := logBuf.String()
	for _, sensitive := range []string{"tacos", "Luis", "Joshua"} {
		if strings.Contains(logged, sensitive) {
			t.Fatalf("audit log leaked user content %q: %s", sensitive, logged)
		}
	}
}

func TestParseExpenseDraftImageSniffingAndSettlementRejection(t *testing.T) {
	app := application{
		assistant: assistant.NewService(assistant.NewSimulatedAnalyzer(), assistant.NewRateLimiter(10, time.Minute)),
	}

	// 1. Disguised non-image payload is rejected.
	badImg := base64.StdEncoding.EncodeToString([]byte("<html>not an image</html>"))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/expenses/parse", strings.NewReader(`{
		"members": [{"id": "m1", "name": "Yo", "is_self": true}],
		"image_base64": "`+badImg+`",
		"image_mime_type": "image/jpeg"
	}`))
	req = req.WithContext(context.WithValue(req.Context(), userIDKey{}, "user_test_2"))
	res := httptest.NewRecorder()
	app.parseExpenseDraft(res, req)
	if res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad image status = %d, want 422", res.Code)
	}

	// 2. Valid PNG magic header succeeds in simulated receipt mode.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	goodImg := base64.StdEncoding.EncodeToString(pngBytes)
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/expenses/parse", strings.NewReader(`{
		"members": [{"id": "m1", "name": "Yo", "is_self": true}, {"id": "m2", "name": "Ana", "is_self": false}],
		"image_base64": "`+goodImg+`",
		"image_mime_type": "image/png"
	}`))
	req2 = req2.WithContext(context.WithValue(req2.Context(), userIDKey{}, "user_test_2"))
	res2 := httptest.NewRecorder()
	app.parseExpenseDraft(res2, req2)
	if res2.Code != http.StatusOK {
		t.Fatalf("valid PNG status = %d, body = %s", res2.Code, res2.Body.String())
	}

	// 3. SPEI transfer text is rejected as unsupported_settlement_receipt.
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/expenses/parse", strings.NewReader(`{
		"members": [{"id": "m1", "name": "Yo", "is_self": true}],
		"text": "Comprobante de transferencia SPEI clave de rastreo 12345"
	}`))
	req3 = req3.WithContext(context.WithValue(req3.Context(), userIDKey{}, "user_test_2"))
	res3 := httptest.NewRecorder()
	app.parseExpenseDraft(res3, req3)
	if res3.Code != http.StatusUnprocessableEntity || !strings.Contains(res3.Body.String(), "unsupported_settlement_receipt") {
		t.Fatalf("SPEI status = %d, body = %s", res3.Code, res3.Body.String())
	}
}
