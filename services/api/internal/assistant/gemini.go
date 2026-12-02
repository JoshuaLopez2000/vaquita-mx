package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultGeminiModel = "gemini-3.5-flash-lite"
	geminiHost         = "generativelanguage.googleapis.com"
	maxGeminiRespBytes = 1 << 20 // 1 MiB response ceiling
)

// GeminiAnalyzer calls Google's Generative Language API using Structured Outputs.
// Credentials are sent exclusively in the x-goog-api-key header so keys never
// appear in URLs or transport error strings.
type GeminiAnalyzer struct {
	apiKey string
	model  string
	client *http.Client
}

func NewGeminiAnalyzer(apiKey, model string, client *http.Client) (*GeminiAnalyzer, error) {
	trimmedKey := strings.TrimSpace(apiKey)
	if trimmedKey == "" {
		return nil, errors.New("GEMINI_API_KEY is required for gemini assistant provider")
	}
	trimmedModel := strings.TrimSpace(model)
	if trimmedModel == "" {
		trimmedModel = DefaultGeminiModel
	}
	if !isValidModelID(trimmedModel) {
		return nil, fmt.Errorf("invalid GEMINI_MODEL %q", trimmedModel)
	}
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	return &GeminiAnalyzer{
		apiKey: trimmedKey,
		model:  trimmedModel,
		client: client,
	}, nil
}

func (g *GeminiAnalyzer) Name() string {
	return "gemini"
}

func isValidModelID(model string) bool {
	if len(model) < 3 || len(model) > 64 {
		return false
	}
	for _, r := range model {
		if (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func (g *GeminiAnalyzer) Extract(ctx context.Context, in AnalyzeInput) (RawExtraction, error) {
	payload, err := buildGeminiRequest(in)
	if err != nil {
		return RawExtraction{}, err
	}
	payload.GenerationConfig.ThinkingConfig = thinkingConfigFor(g.model)
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return RawExtraction{}, err
	}

	endpoint := url.URL{
		Scheme: "https",
		Host:   geminiHost,
		Path:   "/v1beta/models/" + g.model + ":generateContent",
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return RawExtraction{}, ErrProviderUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", g.apiKey)

	resp, err := g.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return RawExtraction{}, ErrProviderUnavailable
		}
		return RawExtraction{}, ErrProviderUnavailable
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxGeminiRespBytes))
	if err != nil {
		return RawExtraction{}, ErrProviderUnavailable
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return RawExtraction{}, ErrRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Log only the status: responses may echo prompt or receipt content.
		slog.Warn("gemini generateContent rejected", "model", g.model, "status", resp.StatusCode)
		return RawExtraction{}, ErrProviderUnavailable
	}

	var parsed geminiResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return RawExtraction{}, ErrProviderUnavailable
	}
	rawJSON := parsed.outputText()
	if rawJSON == "" {
		return RawExtraction{}, ErrUnparseable
	}

	var extraction RawExtraction
	if err := json.Unmarshal([]byte(rawJSON), &extraction); err != nil {
		return RawExtraction{}, ErrProviderUnavailable
	}
	return extraction, nil
}

type geminiRequest struct {
	SystemInstruction geminiContent        `json:"systemInstruction"`
	Contents          []geminiContent      `json:"contents"`
	GenerationConfig  geminiGenerationConf `json:"generationConfig"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	InlineData *geminiInlineData `json:"inlineData,omitempty"`
	Thought    bool              `json:"thought,omitempty"`
}

type geminiInlineData struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiGenerationConf struct {
	Temperature      json.Number          `json:"temperature"`
	ResponseMIMEType string               `json:"responseMimeType"`
	ResponseSchema   map[string]any       `json:"responseSchema"`
	ThinkingConfig   *geminiThinkingLevel `json:"thinkingConfig,omitempty"`
}

type geminiThinkingLevel struct {
	ThinkingLevel string `json:"thinkingLevel"`
}

// thinkingConfigFor keeps structured extraction fast. Gemini 3 models reason
// before answering, and the default thinking level can exceed the request
// timeout; "minimal" is enough for field extraction. Gemini 2.x uses
// thinkingBudget instead, so it is left at its default.
func thinkingConfigFor(model string) *geminiThinkingLevel {
	if strings.HasPrefix(model, "gemini-3") ||
		strings.HasPrefix(model, "gemini-4") ||
		strings.HasSuffix(model, "-latest") {
		return &geminiThinkingLevel{ThinkingLevel: "minimal"}
	}
	return nil
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
}

func (r geminiResponse) outputText() string {
	for _, candidate := range r.Candidates {
		var selected string
		for _, part := range candidate.Content.Parts {
			if part.Thought {
				continue
			}
			if trimmed := strings.TrimSpace(part.Text); trimmed != "" {
				selected = trimmed
			}
		}
		if selected != "" {
			return selected
		}
	}
	return ""
}

func buildGeminiRequest(in AnalyzeInput) (geminiRequest, error) {
	rosterJSON, err := json.Marshal(in.Members)
	if err != nil {
		return geminiRequest{}, err
	}

	sysPrompt := strings.Join([]string{
		"Eres un extractor estructurado para gastos grupales en México (Vaquita MX).",
		"Tu única tarea es extraer hechos estructurados desde texto libre y/o una foto de ticket de consumo. NUNCA inventes miembros ni uses aritmética aproximada.",
		"Reglas estrictas:",
		"1. Clasifica document_kind como:",
		"   - 'expense': si describe una compra, cuenta de restaurante, súper, viaje o recibo de consumo.",
		"   - 'settlement_receipt': si la imagen o el texto es un comprobante de transferencia bancaria (SPEI, CoDi, CEP, depósito o pago de deuda entre personas).",
		"   - 'unsupported': si no hay información de gasto ni monto legible.",
		"2. Moneda (currency): usa 'MXN' cuando esté en pesos mexicanos o '$' sin otra divisa explícita. Si está explícitamente en otra moneda ('USD', 'EUR', etc.), devuelve ese código ISO.",
		"3. Monto total (amount_decimal): devuelve el total exacto como cadena decimal sin símbolos (ej. '450' o '450.50'). En un ticket con propina incluida en el total pagado, usa el total final.",
		"4. Pagadores (payers): registra a cada persona que aportó dinero, con su monto exacto en amount_decimal. Usa el 'id' exacto del miembro cuando coincida con la lista del grupo; si mencionan un nombre que NO está en la lista, escribe ese nombre literal en member_ref. Si el hablante dice 'gasté', 'pagué' o 'puse', es el pagador (is_self=true); si varias personas aportaron ('yo puse 300, Ana 300 y Luis 300'), incluye una entrada por persona. Los montos de payers deben sumar el total del gasto.",
		"5. Participantes:",
		"   - Si dicen 'entre todos' o 'entre N personas' sin nombrar subconjunto específico, deja included_member_refs vacío (significa todos los activos salvo excluidos) y pon N en mentioned_headcount.",
		"   - Si varias personas pagaron y no se menciona a nadie más, deja included_member_refs vacío; el servidor usará a los pagadores como participantes.",
		"   - Si excluyen a alguien (ej. 'pero Luis no paga', 'sin Luis', 'Luis estuvo exento'), pon su id o nombre en excluded_member_refs.",
		"   - Pon exclusion_ambiguous=true cuando frases en español como 'pero X no paga' o 'X no puso' podrían significar tanto que X queda exento como que X sí consumió pero aún debe su parte.",
		"6. Modo de división (split_mode): 'equal' por defecto; 'exact' solo si el usuario o el asignación por persona indica montos exactos por participante; 'percentage' si da porcentajes; 'salary' si pide dividir proporcionalmente al sueldo/salario.",
		"7. Si mencionan una fecha pasada ('ayer', 'el viernes', fecha impresa anterior), anótala brevemente en detected_date_note; no anotes 'hoy' ni la fecha actual.",
		"8. Varios gastos en una frase: si el usuario narra gastos independientes del día (ej. 'tacos 200, uber 150 y café 80'), NO devuelvas varios resultados ni fragmentos: suma los montos, devuelve el total exacto en amount_decimal, una descripción breve que enumere los conceptos y expense_line_count igual al número de gastos independientes. Un ticket, factura o cuenta con varios productos es UN solo gasto: expense_line_count=1.",
		"9. Aritmética: si el usuario da una suma, un total explícito o una operación ('3 tacos de 50 = 150'), usa el total resultante; no uses un subtotal como amount_decimal.",
	}, "\n")

	var userText strings.Builder
	userText.WriteString("Miembros activos del grupo (JSON):\n")
	userText.Write(rosterJSON)
	userText.WriteString(fmt.Sprintf("\nsalary_split_available: %t\n", in.SalarySplitAvailable))
	if in.Text != "" {
		userText.WriteString("\nDescripción del usuario:\n")
		userText.WriteString(in.Text)
	} else {
		userText.WriteString("\nExtrae los datos del comprobante adjunto.")
	}

	userParts := []geminiPart{{Text: userText.String()}}
	if in.Image != nil {
		userParts = append(userParts, geminiPart{
			InlineData: &geminiInlineData{
				MIMEType: in.Image.MIMEType,
				Data:     base64.StdEncoding.EncodeToString(in.Image.Data),
			},
		})
	}

	return geminiRequest{
		SystemInstruction: geminiContent{
			Parts: []geminiPart{{Text: sysPrompt}},
		},
		Contents: []geminiContent{
			{
				Role:  "user",
				Parts: userParts,
			},
		},
		GenerationConfig: geminiGenerationConf{
			Temperature:      json.Number("0.1"),
			ResponseMIMEType: "application/json",
			ResponseSchema:   rawExtractionSchema(),
		},
	}, nil
}

func rawExtractionSchema() map[string]any {
	memberAmountSchema := map[string]any{
		"type":     "OBJECT",
		"required": []string{"member_ref", "amount_decimal"},
		"properties": map[string]any{
			"member_ref":     map[string]any{"type": "STRING"},
			"amount_decimal": map[string]any{"type": "STRING"},
		},
	}
	memberPctSchema := map[string]any{
		"type":     "OBJECT",
		"required": []string{"member_ref", "percentage_decimal"},
		"properties": map[string]any{
			"member_ref":         map[string]any{"type": "STRING"},
			"percentage_decimal": map[string]any{"type": "STRING"},
		},
	}
	return map[string]any{
		"type": "OBJECT",
		"required": []string{
			"document_kind",
			"currency",
			"description",
			"amount_decimal",
			"payers",
			"split_mode",
			"included_member_refs",
			"excluded_member_refs",
			"mentioned_headcount",
			"exclusion_ambiguous",
			"exact_shares",
			"percentage_shares",
			"detected_date_note",
			"expense_line_count",
		},
		"properties": map[string]any{
			"document_kind": map[string]any{
				"type": "STRING",
				"enum": []string{"expense", "settlement_receipt", "unsupported"},
			},
			"currency":       map[string]any{"type": "STRING"},
			"description":    map[string]any{"type": "STRING"},
			"amount_decimal": map[string]any{"type": "STRING"},
			"payers": map[string]any{
				"type":  "ARRAY",
				"items": memberAmountSchema,
			},
			"split_mode": map[string]any{
				"type": "STRING",
				"enum": []string{"equal", "exact", "percentage", "salary"},
			},
			"included_member_refs": map[string]any{
				"type":  "ARRAY",
				"items": map[string]any{"type": "STRING"},
			},
			"excluded_member_refs": map[string]any{
				"type":  "ARRAY",
				"items": map[string]any{"type": "STRING"},
			},
			"mentioned_headcount": map[string]any{"type": "INTEGER"},
			"expense_line_count":  map[string]any{"type": "INTEGER"},
			"exclusion_ambiguous": map[string]any{"type": "BOOLEAN"},
			"exact_shares": map[string]any{
				"type":  "ARRAY",
				"items": memberAmountSchema,
			},
			"percentage_shares": map[string]any{
				"type":  "ARRAY",
				"items": memberPctSchema,
			},
			"detected_date_note": map[string]any{"type": "STRING"},
		},
	}
}
