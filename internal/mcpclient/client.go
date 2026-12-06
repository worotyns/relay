// Package mcpclient is a small Streamable-HTTP MCP client used by the agent
// runtime to expose external tools (search, research, internal APIs) to models.
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const protocolVersion = "2024-11-05"

// Config describes one configured MCP server.
type Config struct {
	ID      string
	Name    string
	URL     string
	Headers map[string]string
	Timeout time.Duration
}

// Tool is an MCP tool definition.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// CallResult is a normalized tool-call result for the model.
type CallResult struct {
	Text       string
	Structured any
	IsError    bool
}

// Client talks JSON-RPC 2.0 to one MCP server over Streamable HTTP.
type Client struct {
	cfg       Config
	http      *http.Client
	mu        sync.Mutex
	nextID    int64
	sessionID string
}

// New creates a client. The caller should call Initialize before ListTools.
func New(cfg Config) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: timeout},
	}
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Initialize negotiates the protocol and captures the session id.
func (c *Client) Initialize(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	params := map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "relay", "version": "0.3.0"},
	}
	if _, err := c.callLocked(ctx, "initialize", params); err != nil {
		return fmt.Errorf("initialize %s: %w", c.cfg.ID, err)
	}
	// Initialized notification; failures are not fatal for stateless servers.
	_, _ = c.notifyLocked(ctx, "notifications/initialized", map[string]any{})
	return nil
}

// ListTools fetches the server tool list.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, err := c.callLocked(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("tools/list: %w", err)
	}
	return out.Tools, nil
}

// CallTool invokes one remote tool.
func (c *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (*CallResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var parsed any
	if len(bytes.TrimSpace(args)) == 0 {
		parsed = map[string]any{}
	} else if err := json.Unmarshal(args, &parsed); err != nil {
		return nil, fmt.Errorf("invalid tool arguments: %w", err)
	}
	raw, err := c.callLocked(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": parsed,
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Structured any  `json:"structuredContent"`
		IsError    bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("tools/call: %w", err)
	}
	var texts []string
	for _, item := range out.Content {
		if item.Type == "text" && item.Text != "" {
			texts = append(texts, item.Text)
		}
	}
	text := strings.Join(texts, "\n")
	if text == "" && out.Structured != nil {
		if b, err := json.Marshal(out.Structured); err == nil {
			text = string(b)
		}
	}
	return &CallResult{Text: text, Structured: out.Structured, IsError: out.IsError}, nil
}

func (c *Client) callLocked(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	body, err := c.post(ctx, rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	defer body.Close()

	contentType := body.Header.Get("Content-Type")
	var resp rpcResponse
	if strings.Contains(contentType, "text/event-stream") {
		resp, err = readSSEResponse(body.Body, id)
	} else {
		err = json.NewDecoder(io.LimitReader(body.Body, 4<<20)).Decode(&resp)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("mcp error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	return resp.Result, nil
}

func (c *Client) notifyLocked(ctx context.Context, method string, params any) (json.RawMessage, error) {
	body, err := c.post(ctx, rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	body.Close()
	return nil, nil
}

func (c *Client) post(ctx context.Context, req rpcRequest) (httpResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return httpResponse{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(payload))
	if err != nil {
		return httpResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set("MCP-Protocol-Version", protocolVersion)
	httpReq.Header.Set("User-Agent", "relay/0.3")
	for k, v := range c.cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	if c.sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return httpResponse{}, err
	}
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return httpResponse{}, fmt.Errorf("mcp %s returned %d: %s", c.cfg.ID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return httpResponse{Header: resp.Header, Body: resp.Body}, nil
}

type httpResponse struct {
	Header http.Header
	Body   io.ReadCloser
}

func (r httpResponse) Close() {
	if r.Body != nil {
		_ = r.Body.Close()
	}
}

func readSSEResponse(r io.Reader, wantID int64) (rpcResponse, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	var data []string
	flush := func() (rpcResponse, bool, error) {
		if len(data) == 0 {
			return rpcResponse{}, false, nil
		}
		raw := strings.Join(data, "\n")
		data = nil
		var resp rpcResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			return rpcResponse{}, false, err
		}
		if resp.ID == wantID {
			return resp, true, nil
		}
		return rpcResponse{}, false, nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if resp, ok, err := flush(); err != nil {
				return rpcResponse{}, err
			} else if ok {
				return resp, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return rpcResponse{}, err
	}
	if resp, ok, err := flush(); err != nil {
		return rpcResponse{}, err
	} else if ok {
		return resp, nil
	}
	return rpcResponse{}, errors.New("stream ended without a matching response")
}
