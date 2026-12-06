package runtime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/worotyns/relay/internal/config"
)

func providerTestClient(t *testing.T, status int, body string) *OpenRouterClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	cfg := &config.Config{}
	cfg.Agents.BaseURL = server.URL
	cfg.Agents.APIKey = "test-key"
	return NewOpenRouterClient(cfg)
}

func completeOnce(t *testing.T, client *OpenRouterClient) error {
	t.Helper()
	_, err := client.Complete(context.Background(), &ChatRequest{
		Model:    "test/model",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	return err
}

func TestProviderErrorIncludesStatusAndDetail(t *testing.T) {
	client := providerTestClient(t, http.StatusUnauthorized,
		`{"error":{"message":"No auth credentials found","code":401}}`)
	err := completeOnce(t, client)
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("expected ProviderError, got %v", err)
	}
	if pe.Code != "provider_auth" || pe.Status != http.StatusUnauthorized {
		t.Fatalf("unexpected provider error: %+v", pe)
	}
	if !strings.Contains(pe.Message, "HTTP 401") || !strings.Contains(pe.Message, "No auth credentials found") {
		t.Fatalf("error detail missing: %q", pe.Message)
	}
}

func TestProviderRejectedDetailIsSanitizedAndTruncated(t *testing.T) {
	long := strings.Repeat("model unavailable ", 40)
	client := providerTestClient(t, http.StatusBadRequest,
		`{"error":{"message":"bad\nrequest: `+long+`"}}`)
	err := completeOnce(t, client)
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("expected ProviderError, got %v", err)
	}
	if strings.Contains(pe.Message, "\n") {
		t.Fatalf("newline leaked into message: %q", pe.Message)
	}
	if len([]rune(pe.Message)) > 300 {
		t.Fatalf("message was not truncated: %d runes", len([]rune(pe.Message)))
	}
	if !strings.Contains(pe.Message, "HTTP 400") {
		t.Fatalf("status missing: %q", pe.Message)
	}
}

func TestProviderDetailIgnoresNonJSON(t *testing.T) {
	if got := providerDetail([]byte("not json")); got != "" {
		t.Fatalf("expected empty detail, got %q", got)
	}
}
