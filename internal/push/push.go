// Package push envía notificaciones push vía Firebase Cloud Messaging (HTTP v1).
//
// Diseño server-side: las credenciales (service account) nunca salen del
// backend. Si no hay credenciales configuradas, Enabled() es false y Send() es
// un no-op silencioso; las notificaciones in-app siguen funcionando igual.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const fcmScope = "https://www.googleapis.com/auth/firebase.messaging"

// Sender envía mensajes a FCM usando un token OAuth2 del service account.
type Sender struct {
	projectID   string
	tokenSource oauth2.TokenSource
	http        *http.Client
	enabled     bool
}

// NewSender crea el emisor. credentialsJSON tiene prioridad; si está vacío y
// credentialsFile apunta a un archivo, lo lee. Si no hay credenciales,
// devuelve un Sender deshabilitado (no-op), sin error.
func NewSender(ctx context.Context, projectID, credentialsJSON, credentialsFile string) (*Sender, error) {
	raw := []byte(credentialsJSON)
	if len(raw) == 0 && credentialsFile != "" {
		data, err := os.ReadFile(credentialsFile)
		if err != nil {
			return &Sender{enabled: false}, fmt.Errorf("leer credenciales FCM: %w", err)
		}
		raw = data
	}
	if len(raw) == 0 || projectID == "" {
		return &Sender{enabled: false}, nil
	}

	creds, err := google.CredentialsFromJSON(ctx, raw, fcmScope)
	if err != nil {
		return &Sender{enabled: false}, fmt.Errorf("credenciales FCM inválidas: %w", err)
	}

	return &Sender{
		projectID:   projectID,
		tokenSource: creds.TokenSource,
		http:        &http.Client{Timeout: 15 * time.Second},
		enabled:     true,
	}, nil
}

// Enabled indica si el push está configurado.
func (s *Sender) Enabled() bool { return s != nil && s.enabled }

type fcmMessage struct {
	Message struct {
		Token        string            `json:"token"`
		Notification fcmNotification   `json:"notification"`
		Data         map[string]string `json:"data,omitempty"`
	} `json:"message"`
}

type fcmNotification struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Send envía una notificación a un único token. Devuelve error si FCM rechaza.
func (s *Sender) Send(ctx context.Context, token, title, body string, data map[string]string) error {
	if !s.Enabled() {
		return nil
	}

	tok, err := s.tokenSource.Token()
	if err != nil {
		return fmt.Errorf("token OAuth FCM: %w", err)
	}

	var msg fcmMessage
	msg.Message.Token = token
	msg.Message.Notification = fcmNotification{Title: title, Body: body}
	msg.Message.Data = data

	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	url := fmt.Sprintf("https://fcm.googleapis.com/v1/projects/%s/messages:send", s.projectID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("FCM respondió status %d", resp.StatusCode)
	}
	return nil
}

// SendToMany envía a varios tokens y devuelve la lista de tokens inválidos
// (status 404/400) para que el llamador pueda limpiarlos.
func (s *Sender) SendToMany(ctx context.Context, tokens []string, title, body string, data map[string]string) (invalid []string) {
	if !s.Enabled() {
		return nil
	}
	for _, t := range tokens {
		if err := s.Send(ctx, t, title, body, data); err != nil {
			invalid = append(invalid, t)
		}
	}
	return invalid
}
