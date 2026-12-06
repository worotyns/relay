package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/agents"
	"github.com/worotyns/relay/internal/config"
)

const (
	providerRequestTimeout = 60 * time.Second
	providerMaxAttempts    = 3
	providerMaxBodyBytes   = 2 << 20
)

// ErrToolsUnsupported signals that the provider rejected a request because it
// does not support tool calling. The worker retries once without tools.
var ErrToolsUnsupported = errors.New("provider does not support tools")

// ChatMessage is one OpenAI-compatible message.
type ChatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolCall is an OpenAI-compatible tool call.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction carries the tool name and JSON-encoded arguments.
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ChatRequest is the request body sent to the provider.
type ChatRequest struct {
	Model       string
	Messages    []ChatMessage
	Tools       []agents.Function
	ToolChoice  string
	MaxTokens   int
	Temperature *float64
}

// ChatResponse is the parsed provider response.
type ChatResponse struct {
	Model   string
	Choices []Choice
	Usage   Usage
}

// Choice is one completion choice.
type Choice struct {
	Message      ChatMessage
	FinishReason string
}

// Usage is token and cost accounting returned by the provider.
type Usage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	Cost             float64 `json:"cost"`
}

// ProviderError is a sanitized provider failure. It intentionally carries no
// raw request or response payload.
type ProviderError struct {
	Code      string
	Message   string
	Status    int
	Retryable bool
}

func (e *ProviderError) Error() string {
	return e.Code + ": " + e.Message
}

// Completer is the model gateway used by the worker.
type Completer interface {
	Complete(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
}

// OpenRouterClient talks to an OpenAI-compatible chat completions endpoint.
type OpenRouterClient struct {
	baseURL string
	apiKey  string
	http    *http.Client
	referer string
}

// NewOpenRouterClient builds a client from configuration.
func NewOpenRouterClient(cfg *config.Config) *OpenRouterClient {
	base := strings.TrimRight(strings.TrimSpace(cfg.Agents.BaseURL), "/")
	if base == "" {
		base = "https://openrouter.ai/api/v1"
	}
	referer := strings.TrimRight(cfg.Server.BaseURL, "/")
	return &OpenRouterClient{
		baseURL: base,
		apiKey:  cfg.Agents.APIKey,
		http:    &http.Client{},
		referer: referer,
	}
}

type wireRequest struct {
	Model       string            `json:"model"`
	Messages    []ChatMessage     `json:"messages"`
	Tools       []agents.Function `json:"tools,omitempty"`
	ToolChoice  string            `json:"tool_choice,omitempty"`
	MaxTokens   int               `json:"max_tokens,omitempty"`
	Temperature *float64          `json:"temperature,omitempty"`
	Usage       map[string]any    `json:"usage,omitempty"`
}

type wireResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message      ChatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Complete sends one chat completion. It retries 429/5xx responses with
// exponential backoff and jitter, and enforces a 60 s per-attempt timeout.
func (c *OpenRouterClient) Complete(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	req.Model = normalizeModel(req.Model)
	body, err := json.Marshal(wireRequest{
		Model:       req.Model,
		Messages:    req.Messages,
		Tools:       req.Tools,
		ToolChoice:  req.ToolChoice,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Usage:       map[string]any{"include": true},
	})
	if err != nil {
		return nil, &ProviderError{Code: "request_encoding", Message: "Could not encode the model request."}
	}

	endpoint := c.baseURL + "/chat/completions"
	var lastErr error
	for attempt := 0; attempt < providerMaxAttempts; attempt++ {
		if attempt > 0 {
			if !sleepContext(ctx, backoff(attempt)) {
				return nil, ctx.Err()
			}
		}

		requestCtx, cancel := context.WithTimeout(ctx, providerRequestTimeout)
		httpReq, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			cancel()
			return nil, &ProviderError{Code: "request_build", Message: "Could not build the model request."}
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json")
		if c.apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		if c.referer != "" {
			httpReq.Header.Set("HTTP-Referer", c.referer)
		}
		httpReq.Header.Set("X-Title", "Relay")

		resp, err := c.http.Do(httpReq)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = &ProviderError{Code: "provider_unavailable", Message: "The model provider could not be reached.", Retryable: true}
			if attempt+1 < providerMaxAttempts {
				continue
			}
			return nil, lastErr
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, providerMaxBodyBytes))
		resp.Body.Close()
		cancel()
		if readErr != nil {
			lastErr = &ProviderError{Code: "provider_response", Message: "The model provider returned an unreadable response.", Retryable: true}
			if attempt+1 < providerMaxAttempts {
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var parsed wireResponse
			if err := json.Unmarshal(raw, &parsed); err != nil {
				return nil, &ProviderError{Code: "provider_response", Message: "The model provider returned an invalid response."}
			}
			if parsed.Error != nil {
				return nil, &ProviderError{Code: "provider_error",
					Message: withProviderDetail("The model provider rejected the request.", parsed.Error.Message)}
			}
			if len(parsed.Choices) == 0 {
				return nil, &ProviderError{Code: "provider_empty_response", Message: "The model provider returned no choices."}
			}
			out := &ChatResponse{Model: parsed.Model, Usage: parsed.Usage}
			for _, ch := range parsed.Choices {
				out.Choices = append(out.Choices, Choice{Message: ch.Message, FinishReason: ch.FinishReason})
			}
			return out, nil
		}

		lower := strings.ToLower(string(raw))
		detail := providerDetail(raw)
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity {
			if strings.Contains(lower, "tool") || strings.Contains(lower, "function call") {
				return nil, ErrToolsUnsupported
			}
			return nil, &ProviderError{Code: "provider_rejected",
				Message: withProviderDetail(fmt.Sprintf("The model provider rejected the request (HTTP %d).", resp.StatusCode), detail),
				Status:  resp.StatusCode}
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, &ProviderError{Code: "provider_auth",
				Message: withProviderDetail(fmt.Sprintf("The model provider rejected the credentials (HTTP %d).", resp.StatusCode), detail),
				Status:  resp.StatusCode}
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = &ProviderError{
				Code:      "provider_unavailable",
				Message:   withProviderDetail(fmt.Sprintf("The model provider is temporarily unavailable (HTTP %d).", resp.StatusCode), detail),
				Status:    resp.StatusCode,
				Retryable: true,
			}
			if attempt+1 < providerMaxAttempts {
				continue
			}
			return nil, lastErr
		}
		return nil, &ProviderError{Code: "provider_error",
			Message: withProviderDetail(fmt.Sprintf("The model provider returned an error (HTTP %d).", resp.StatusCode), detail),
			Status:  resp.StatusCode}
	}
	if lastErr == nil {
		lastErr = &ProviderError{Code: "provider_unavailable", Message: "The model provider is temporarily unavailable."}
	}
	return nil, lastErr
}

// providerDetail extracts the provider's own error message (for example
// "model not found" or "insufficient credits"). It is data from the provider,
// collapsed to one line and truncated, never a raw request or response dump.
func providerDetail(raw []byte) string {
	var parsed struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Error == nil {
		return ""
	}
	return sanitizeProviderText(parsed.Error.Message)
}

func withProviderDetail(base, detail string) string {
	detail = sanitizeProviderText(detail)
	if detail == "" {
		return base
	}
	return base + " " + detail
}

func sanitizeProviderText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

func backoff(attempt int) time.Duration {
	base := 500 * time.Millisecond * time.Duration(1<<min(attempt, 5))
	jitter := time.Duration(rand.Int63n(int64(250 * time.Millisecond)))
	return base + jitter
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ Completer = (*OpenRouterClient)(nil)

func normalizeModel(model string) string {
	model = strings.TrimSpace(model)
	const prefix = "openrouter/"
	if len(model) >= len(prefix) && strings.EqualFold(model[:len(prefix)], prefix) {
		return strings.TrimSpace(model[len(prefix):])
	}
	return model
}
