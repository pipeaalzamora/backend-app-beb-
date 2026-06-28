// Package ai provee un cliente liviano para proveedores LLM compatibles con la
// API de OpenAI (OpenAI, Groq, Together, Azure OpenAI, OpenRouter, etc.).
//
// El diseño es deliberadamente server-side: la API key nunca sale del backend.
// Si no hay API key configurada, Enabled() devuelve false y los handlers deben
// degradar con gracia (contenido estático) en lugar de fallar.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// ErrNotConfigured indica que no hay API key de IA configurada.
var ErrNotConfigured = errors.New("IA no configurada")

// Message es un mensaje del chat (role: system|user|assistant).
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Client habla con un endpoint de chat completions compatible con OpenAI.
type Client struct {
	apiKey  string
	baseURL string
	model   string
	http    *http.Client
}

// NewClient crea el cliente. Si apiKey está vacío, Enabled() será false.
func NewClient(apiKey, baseURL, model string) *Client {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if model == "" {
		model = "gpt-4o-mini"
	}
	return &Client{
		apiKey:  apiKey,
		baseURL: baseURL,
		model:   model,
		http:    &http.Client{Timeout: 45 * time.Second},
	}
}

// Enabled indica si la IA está configurada y puede usarse.
func (c *Client) Enabled() bool { return c != nil && c.apiKey != "" }

type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature float64   `json:"temperature"`
	MaxTokens   int       `json:"max_tokens"`
}

type chatResponse struct {
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Chat envía la conversación y devuelve la respuesta del asistente.
func (c *Client) Chat(ctx context.Context, messages []Message) (string, error) {
	if !c.Enabled() {
		return "", ErrNotConfigured
	}

	payload, err := json.Marshal(chatRequest{
		Model:       c.model,
		Messages:    messages,
		Temperature: 0.4,
		MaxTokens:   700,
	})
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Error != nil {
		return "", fmt.Errorf("proveedor IA: %s", out.Error.Message)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("proveedor IA respondió status %d", resp.StatusCode)
	}
	if len(out.Choices) == 0 {
		return "", errors.New("respuesta de IA vacía")
	}
	return out.Choices[0].Message.Content, nil
}
