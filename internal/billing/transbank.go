// Package billing integra la pasarela de pago Transbank Webpay Plus (REST) y
// la lógica de suscripción premium.
//
// En modo "integration" usa el ambiente de pruebas de Transbank; en
// "production" usa el ambiente real. Las credenciales se inyectan por config.
package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	integrationBaseURL = "https://webpay3gint.transbank.cl"
	productionBaseURL  = "https://webpay3g.transbank.cl"
	createPath         = "/rswebpaytransaction/api/webpay/v1.2/transactions"
)

// Transbank es el cliente de Webpay Plus.
type Transbank struct {
	commerceCode string
	apiKey       string
	baseURL      string
	http         *http.Client
}

// NewTransbank crea el cliente. environment: "production" usa el ambiente real;
// cualquier otro valor usa integración (sandbox).
func NewTransbank(environment, commerceCode, apiKey string) *Transbank {
	base := integrationBaseURL
	if environment == "production" {
		base = productionBaseURL
	}
	return &Transbank{
		commerceCode: commerceCode,
		apiKey:       apiKey,
		baseURL:      base,
		http:         &http.Client{Timeout: 20 * time.Second},
	}
}

// CreateResponse es la respuesta de crear una transacción.
type CreateResponse struct {
	Token string `json:"token"`
	URL   string `json:"url"`
}

// CommitResponse es la respuesta de confirmar (commit) una transacción.
type CommitResponse struct {
	VCI               string  `json:"vci"`
	Amount            float64 `json:"amount"`
	Status            string  `json:"status"`
	BuyOrder          string  `json:"buy_order"`
	SessionID         string  `json:"session_id"`
	CardDetail        struct {
		CardNumber string `json:"card_number"`
	} `json:"card_detail"`
	AccountingDate    string `json:"accounting_date"`
	TransactionDate   string `json:"transaction_date"`
	AuthorizationCode string `json:"authorization_code"`
	PaymentTypeCode   string `json:"payment_type_code"`
	ResponseCode      int    `json:"response_code"`
}

// Authorized indica si la transacción fue aprobada.
func (r CommitResponse) Authorized() bool {
	return r.Status == "AUTHORIZED" && r.ResponseCode == 0
}

// Create inicia una transacción Webpay. Devuelve token + URL a la que el cliente
// debe redirigir (POST form con token_ws).
func (t *Transbank) Create(ctx context.Context, buyOrder, sessionID string, amountCLP int, returnURL string) (*CreateResponse, error) {
	body := map[string]any{
		"buy_order":  buyOrder,
		"session_id": sessionID,
		"amount":     amountCLP,
		"return_url": returnURL,
	}
	var out CreateResponse
	if err := t.do(ctx, http.MethodPost, t.baseURL+createPath, body, &out); err != nil {
		return nil, err
	}
	if out.Token == "" || out.URL == "" {
		return nil, fmt.Errorf("respuesta de Transbank incompleta")
	}
	return &out, nil
}

// Commit confirma una transacción tras el retorno del usuario desde Webpay.
func (t *Transbank) Commit(ctx context.Context, token string) (*CommitResponse, error) {
	var out CommitResponse
	url := fmt.Sprintf("%s%s/%s", t.baseURL, createPath, token)
	if err := t.do(ctx, http.MethodPut, url, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (t *Transbank) do(ctx context.Context, method, url string, body any, out any) error {
	var reader *bytes.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	} else {
		reader = bytes.NewReader([]byte{})
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Tbk-Api-Key-Id", t.commerceCode)
	req.Header.Set("Tbk-Api-Key-Secret", t.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Transbank respondió status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
