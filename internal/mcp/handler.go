// Package mcp implements Relay's native MCP Streamable HTTP endpoint.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/worotyns/relay/internal/agents"
	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/store"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "relay"
	serverVersion   = "0.3.0"
	maxBodyBytes    = 1 << 20
)

// mcpHandler serves JSON-RPC 2.0 over POST /mcp.
type mcpHandler struct {
	cfg      *config.Config
	store    *store.Store
	auth     *auth.Service
	log      *slog.Logger
	registry *agents.Registry
}

// NewHandler creates the MCP HTTP handler. It is mounted at POST /mcp.
func NewHandler(cfg *config.Config, st *store.Store, authSvc *auth.Service, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.Default()
	}
	return &mcpHandler{
		cfg:      cfg,
		store:    st,
		auth:     authSvc,
		log:      log,
		registry: agents.NewRegistry(st, nil),
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (h *mcpHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeAuthError(w, http.StatusMethodNotAllowed, -32600, "Use POST for MCP requests.")
		return
	}

	user, token, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	scopes := []string{}
	if token != nil {
		scopes = token.Scopes
	}
	maxDepth := 2
	if h.cfg != nil && h.cfg.Agents.MaxAgentDepth > 0 {
		maxDepth = h.cfg.Agents.MaxAgentDepth
	}
	cc := agents.CallContext{
		ActorID:         user.ID,
		IsInstanceAdmin: user.IsInstanceAdmin,
		Scopes:          scopes,
		MaxAgentDepth:   maxDepth,
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error.", nil)
		return
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		writeRPCError(w, http.StatusBadRequest, nil, -32600, "Invalid Request.", nil)
		return
	}
	if strings.HasPrefix(trimmed, "[") {
		writeRPCError(w, http.StatusBadRequest, nil, -32600, "Batch requests are not supported.", nil)
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error.", nil)
		return
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		writeRPCError(w, http.StatusBadRequest, req.ID, -32600, "Invalid Request.", nil)
		return
	}

	notification := len(req.ID) == 0
	if notification {
		// MCP notifications (notifications/initialized and future ones) are
		// accepted without a response body.
		w.WriteHeader(http.StatusAccepted)
		return
	}

	result, rpcErr := h.dispatch(r.Context(), cc, req)
	if rpcErr != nil {
		writeRPCError(w, http.StatusOK, req.ID, rpcErr.Code, rpcErr.Message, rpcErr.Data)
		return
	}
	writeRPCResult(w, req.ID, result)
}

func (h *mcpHandler) authenticate(w http.ResponseWriter, r *http.Request) (*store.User, *store.APIToken, bool) {
	bearer := bearerToken(r)
	if bearer == "" {
		writeAuthError(w, http.StatusUnauthorized, -32001, "Authentication required.")
		return nil, nil, false
	}
	user, token, err := h.auth.Authenticate(r.Context(), "", bearer)
	if err != nil || user == nil {
		writeAuthError(w, http.StatusUnauthorized, -32001, "Invalid or expired token.")
		return nil, nil, false
	}
	if user.UserType == "agent" {
		writeAuthError(w, http.StatusUnauthorized, -32001, "Agents cannot authenticate interactively.")
		return nil, nil, false
	}
	if token == nil {
		writeAuthError(w, http.StatusUnauthorized, -32001, "A bearer token is required.")
		return nil, nil, false
	}
	return user, token, true
}

func (h *mcpHandler) dispatch(ctx context.Context, cc agents.CallContext, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    serverName,
				"version": serverVersion,
			},
			"instructions": "Relay tools expose the timeline, Spaces, posts, comments, agents and " +
				"schema-backed collections. Vault content is never available.",
		}, nil
	case "notifications/initialized", "initialized":
		return map[string]any{}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools, err := h.registry.AllowedTools(ctx, cc)
		if err != nil {
			if errors.Is(err, store.ErrForbidden) {
				return nil, &rpcError{Code: -32001, Message: "Forbidden."}
			}
			h.log.Error("mcp tools/list", "error", err)
			return nil, &rpcError{Code: -32603, Message: "Internal error."}
		}
		return map[string]any{"tools": agents.MCPTools(tools)}, nil
	case "tools/call":
		return h.callTool(ctx, cc, req.Params)
	default:
		return nil, &rpcError{Code: -32601, Message: "Method not found."}
	}
}

func (h *mcpHandler) callTool(ctx context.Context, cc agents.CallContext, rawParams json.RawMessage) (any, *rpcError) {
	if len(rawParams) == 0 || string(rawParams) == "null" {
		return nil, &rpcError{Code: -32602, Message: "Invalid params: name is required."}
	}
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "Invalid params."}
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, &rpcError{Code: -32602, Message: "Invalid params: name is required."}
	}
	args := params.Arguments
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	result := h.registry.Execute(ctx, cc, name, args)
	text, err := json.Marshal(result)
	if err != nil {
		text = []byte(`{"ok":false,"error":{"code":"internal","message":"Internal error."}}`)
	}
	return map[string]any{
		"content": []any{
			map[string]any{"type": "text", "text": string(text)},
		},
		"structuredContent": result,
		"isError":           !result.OK,
	}, nil
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	if id == nil {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func writeRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string, data any) {
	if id == nil {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message, Data: data},
	})
}

func writeAuthError(w http.ResponseWriter, status, code int, message string) {
	writeRPCError(w, status, json.RawMessage("null"), code, message, nil)
}
