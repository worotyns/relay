package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/worotyns/relay/internal/agents"
	"github.com/worotyns/relay/internal/store"
)

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	items := make([]map[string]string, 0, len(s.cfg.Agents.MCPServers))
	for _, srv := range s.cfg.Agents.MCPServers {
		items = append(items, map[string]string{"id": srv.ID, "name": srv.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListAgentTools(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	items := make([]map[string]any, 0)
	for _, tool := range agents.Definitions() {
		// Agents publish their final message automatically; the comment tool is
		// for human/MCP callers only.
		if tool.Name == agents.ToolCommentCreate {
			continue
		}
		items = append(items, map[string]any{
			"name": tool.Name, "description": tool.Description, "write": tool.Write,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "default": agents.DefaultAgentToolNames(),
	})
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	agents, err := s.store.ListAgents(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": agents})
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	var in struct {
		Username        string          `json:"username"`
		DisplayName     string          `json:"display_name"`
		Provider        string          `json:"provider"`
		Model           string          `json:"model"`
		SystemPrompt    string          `json:"system_prompt"`
		Config          json.RawMessage `json:"config"`
		MCPServers      []string        `json:"mcp_servers"`
		ToolPermissions json.RawMessage `json:"tool_permissions"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	if !validUsername(in.Username) {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Invalid agent username.")
		return
	}
	if in.Provider == "" {
		in.Provider = "openrouter"
	}
	if in.Provider != "openrouter" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Unsupported provider.")
		return
	}
	in.Model = normalizeAgentModel(in.Model)
	if in.Model == "" {
		in.Model = normalizeAgentModel(s.cfg.Agents.DefaultModel)
	}
	if len(in.SystemPrompt) > 20000 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "System prompt is too long.")
		return
	}
	config := "{}"
	if len(in.Config) > 0 {
		config = string(in.Config)
	}
	if err := s.validateMCPServers(in.MCPServers); err != nil {
		s.fail(w, r, err)
		return
	}
	agent, err := s.store.CreateAgent(r.Context(), in.Username, strings.TrimSpace(in.DisplayName),
		in.Provider, strings.TrimSpace(in.Model), in.SystemPrompt, config)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(in.MCPServers) > 0 {
		if err := s.store.SetAgentMCPServers(r.Context(), agent.ID, in.MCPServers); err != nil {
			s.fail(w, r, err)
			return
		}
		agent, _ = s.store.AgentByID(r.Context(), agent.ID)
	}
	if len(in.ToolPermissions) > 0 {
		perms, err := normalizeToolPermissions(in.ToolPermissions)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if err := s.store.SetAgentToolPermissions(r.Context(), agent.ID, perms); err != nil {
			s.fail(w, r, err)
			return
		}
		agent, _ = s.store.AgentByID(r.Context(), agent.ID)
	}
	writeJSON(w, http.StatusCreated, agent)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	agent, err := s.store.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	var in struct {
		DisplayName     string          `json:"display_name"`
		Model           string          `json:"model"`
		SystemPrompt    string          `json:"system_prompt"`
		Config          json.RawMessage `json:"config"`
		Enabled         *bool           `json:"enabled"`
		MCPServers      *[]string       `json:"mcp_servers"`
		ToolPermissions json.RawMessage `json:"tool_permissions"`
	}
	if err := decodeJSON(w, r, &in, 256<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	config := ""
	if len(in.Config) > 0 {
		config = string(in.Config)
	}
	if in.MCPServers != nil {
		if err := s.validateMCPServers(*in.MCPServers); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	agent, err := s.store.UpdateAgent(r.Context(), r.PathValue("id"), strings.TrimSpace(in.DisplayName),
		normalizeAgentModel(in.Model), in.SystemPrompt, config, in.Enabled)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if in.MCPServers != nil {
		if err := s.store.SetAgentMCPServers(r.Context(), agent.ID, *in.MCPServers); err != nil {
			s.fail(w, r, err)
			return
		}
		agent, _ = s.store.AgentByID(r.Context(), agent.ID)
	}
	if len(in.ToolPermissions) > 0 {
		perms, err := normalizeToolPermissions(in.ToolPermissions)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if err := s.store.SetAgentToolPermissions(r.Context(), agent.ID, perms); err != nil {
			s.fail(w, r, err)
			return
		}
		agent, _ = s.store.AgentByID(r.Context(), agent.ID)
	}
	writeJSON(w, http.StatusOK, agent)
}

func (s *Server) handleInvokeAgent(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "agents:invoke") {
		return
	}
	agent, err := s.store.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !agent.Enabled {
		writeError(w, r, http.StatusConflict, "conflict", "Agent is disabled.")
		return
	}
	var in struct {
		SpaceSlug string `json:"space_slug"`
		Prompt    string `json:"prompt"`
		PostID    string `json:"post_id"`
		CommentID string `json:"comment_id"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, in.SpaceSlug, true)
	if !ok {
		return
	}
	enabled, _, err := s.store.SpaceAgentEnabled(r.Context(), sp.ID, agent.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !enabled {
		writeError(w, r, http.StatusForbidden, "forbidden", "Agent is not assigned to this Space.")
		return
	}
	if len(strings.TrimSpace(in.Prompt)) > 8000 {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Prompt is too long.")
		return
	}
	var postID, commentID *string
	if in.PostID != "" {
		post, err := s.store.GetPost(r.Context(), in.PostID, u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if post.Space.ID != sp.ID {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Post is in another Space.")
			return
		}
		postID = &post.ID
	}
	if in.CommentID != "" {
		comment, err := s.store.GetComment(r.Context(), in.CommentID, u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		post, err := s.store.GetPost(r.Context(), comment.PostID, u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if post.Space.ID != sp.ID {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Comment is in another Space.")
			return
		}
		if postID != nil && *postID != post.ID {
			writeError(w, r, http.StatusBadRequest, "validation_failed", "Comment belongs to another post.")
			return
		}
		postID = &post.ID
		commentID = &comment.ID
	}
	run, err := s.store.CreateRun(r.Context(), agent.ID, sp.ID, postID, commentID,
		strings.TrimSpace(in.Prompt), 0, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleAgentComment(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	if !s.requireScope(w, r, "comments:write") {
		return
	}
	post, err := s.store.GetPost(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sp, _, ok := s.spaceFor(w, r, post.Space.Slug, true)
	if !ok {
		return
	}
	var in struct {
		AgentID  string  `json:"agent_id"`
		ParentID *string `json:"parent_id"`
		Content  string  `json:"content"`
	}
	if err := decodeJSON(w, r, &in, 64<<10); err != nil {
		s.fail(w, r, err)
		return
	}
	agent, err := s.store.AgentByID(r.Context(), in.AgentID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !agent.Enabled {
		writeError(w, r, http.StatusConflict, "conflict", "Agent is disabled.")
		return
	}
	enabled, _, err := s.store.SpaceAgentEnabled(r.Context(), sp.ID, agent.ID)
	if err != nil || !enabled {
		writeError(w, r, http.StatusForbidden, "forbidden", "Agent is not assigned to this Space.")
		return
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		writeError(w, r, http.StatusBadRequest, "validation_failed", "Content is required.")
		return
	}
	if !strings.Contains(strings.ToLower(content), "@"+strings.ToLower(agent.Username)) {
		content = "@" + agent.Username + " " + content
	}
	comment, err := s.store.CreateComment(r.Context(), store.CreateCommentInput{
		PostID: post.ID, AuthorID: u.ID, ParentID: in.ParentID, Content: content,
		MaxAgentDepth: s.cfg.Agents.MaxAgentDepth,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Deliberately no mention/email/push notifications: this is an internal
	// instruction to the agent, not a message to the email guest. The agent run
	// is already enqueued by mention resolution inside CreateComment.
	_, _ = s.events.Emit(r.Context(), "comment.created", sp.ID, u.ID, map[string]any{
		"post_id": post.ID,
		"comment": comment,
	})
	writeJSON(w, http.StatusCreated, comment)
}

func (s *Server) handleAgentRuns(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	agent, err := s.store.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	runs, err := s.store.ListRuns(r.Context(), agent.ID, 50)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": runs})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	if s.requireUser(w, r) == nil {
		return
	}
	run, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	events, err := s.store.ListRunEvents(r.Context(), run.ID, 100)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "events": events})
}

func (s *Server) handleGetRunLog(w http.ResponseWriter, r *http.Request) {
	if s.requireAdmin(w, r) == nil {
		return
	}
	run, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	path := filepath.Join(s.cfg.DataDir, "logs", filepath.Base(run.ID)+".log")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"log": string(data)})
}

func (s *Server) handleRetryRun(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	run, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if run.Status != "failed" && run.Status != "cancelled" {
		writeError(w, r, http.StatusConflict, "conflict", "Only failed or cancelled runs can be retried.")
		return
	}
	if !u.IsInstanceAdmin {
		role, err := s.store.MemberRole(r.Context(), run.SpaceID, u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if role != "admin" {
			writeError(w, r, http.StatusForbidden, "forbidden", "Space admin required to retry runs.")
			return
		}
	}
	agent, err := s.store.AgentByID(r.Context(), run.AgentID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !agent.Enabled {
		writeError(w, r, http.StatusConflict, "conflict", "Agent is disabled.")
		return
	}
	retry, err := s.store.CreateRun(r.Context(), run.AgentID, run.SpaceID,
		run.TriggerPostID, run.TriggerComment, run.Prompt, run.Depth, run.ParentRunID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, retry)
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	u := s.requireUser(w, r)
	if u == nil {
		return
	}
	run, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !u.IsInstanceAdmin {
		role, err := s.store.MemberRole(r.Context(), run.SpaceID, u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if role != "admin" {
			writeError(w, r, http.StatusForbidden, "forbidden", "Space admin required to cancel runs.")
			return
		}
	}
	if err := s.store.CancelRun(r.Context(), run.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// normalizeAgentModel removes a leading "openrouter/" that users sometimes copy
// from provider listings. OpenRouter expects "vendor/model", not
// "openrouter/vendor/model".
func normalizeAgentModel(model string) string {
	model = strings.TrimSpace(model)
	const prefix = "openrouter/"
	if len(model) >= len(prefix) && strings.EqualFold(model[:len(prefix)], prefix) {
		return strings.TrimSpace(model[len(prefix):])
	}
	return model
}

func (s *Server) validateMCPServers(ids []string) error {
	known := map[string]bool{}
	for _, srv := range s.cfg.Agents.MCPServers {
		known[srv.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return store.ErrInvalid
		}
	}
	return nil
}

func normalizeToolPermissions(raw json.RawMessage) (string, error) {
	var doc struct {
		Allow []string `json:"allow"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", store.ErrInvalid
	}
	for _, name := range doc.Allow {
		if !agents.IsKnownTool(name) {
			return "", store.ErrInvalid
		}
	}
	out, _ := json.Marshal(doc)
	return string(out), nil
}
