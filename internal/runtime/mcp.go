package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/agents"
	"github.com/worotyns/relay/internal/mcpclient"
	"github.com/worotyns/relay/internal/store"
)

type mcpToolBinding struct {
	client     *mcpclient.Client
	remoteName string
	serverID   string
}

// loadMCPTools initializes the MCP servers selected by the agent and converts
// their tools into model functions. A broken server is reported to the run but
// does not prevent native tools from working.
func (w *Worker) loadMCPTools(ctx context.Context, run *store.AgentRun, agent *store.Agent) ([]agents.Function, map[string]mcpToolBinding) {
	bindings := map[string]mcpToolBinding{}
	if w.cfg == nil || len(agent.MCPServers) == 0 {
		return nil, bindings
	}
	configured := map[string]mcpclient.Config{}
	for _, srv := range w.cfg.Agents.MCPServers {
		timeout := time.Duration(srv.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		configured[srv.ID] = mcpclient.Config{
			ID: srv.ID, Name: srv.Name, URL: srv.URL, Headers: srv.Headers, Timeout: timeout,
		}
	}
	var functions []agents.Function
	for _, id := range agent.MCPServers {
		cfg, ok := configured[id]
		if !ok {
			w.addEvent(ctx, run.ID, "mcp_error", map[string]any{"server": id, "error": "not configured"})
			continue
		}
		client := mcpclient.New(cfg)
		initCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		err := client.Initialize(initCtx)
		cancel()
		if err != nil {
			w.addEvent(ctx, run.ID, "mcp_error", map[string]any{"server": id, "error": sanitizeMCPError(err)})
			w.log.Warn("mcp initialize", "server", id, "run_id", run.ID, "error", err)
			continue
		}
		listCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		tools, err := client.ListTools(listCtx)
		cancel()
		if err != nil {
			w.addEvent(ctx, run.ID, "mcp_error", map[string]any{"server": id, "error": sanitizeMCPError(err)})
			w.log.Warn("mcp tools/list", "server", id, "run_id", run.ID, "error", err)
			continue
		}
		w.addEvent(ctx, run.ID, "mcp_ready", map[string]any{"server": id, "tools": len(tools)})
		for _, tool := range tools {
			if len(functions) >= 64 {
				break
			}
			name := mcpToolName(id, tool.Name)
			if name == "" {
				continue
			}
			if _, exists := bindings[name]; exists {
				continue
			}
			desc := strings.TrimSpace(tool.Description)
			desc = "MCP " + cfg.Name + " · " + desc
			functions = append(functions, agents.Function{
				Type: "function",
				Function: agents.FunctionDef{
					Name:        name,
					Description: truncateRunes(desc, 1000),
					Parameters:  tool.InputSchema,
				},
			})
			bindings[name] = mcpToolBinding{client: client, remoteName: tool.Name, serverID: id}
		}
	}
	return functions, bindings
}

// executeMCPTool calls a remote MCP tool and normalizes its result for the model.
func (w *Worker) executeMCPTool(ctx context.Context, run *store.AgentRun, binding mcpToolBinding, args json.RawMessage) agents.Result {
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := binding.client.CallTool(callCtx, binding.remoteName, args)
	if err != nil {
		w.addEvent(ctx, run.ID, "mcp_error", map[string]any{
			"server": binding.serverID, "tool": binding.remoteName, "error": sanitizeMCPError(err),
		})
		return agents.Result{OK: false, Error: &agents.Error{Code: "mcp_error", Message: "MCP tool call failed."}}
	}
	if res.IsError {
		return agents.Result{OK: false, Error: &agents.Error{Code: "mcp_tool_error", Message: truncateRunes(res.Text, 2000)}}
	}
	var data any = res.Structured
	if data == nil {
		data = map[string]any{"text": truncateRunes(res.Text, 8000)}
	}
	return agents.Result{OK: true, Data: data}
}

func mcpToolName(serverID, tool string) string {
	clean := func(v string) string {
		var b strings.Builder
		for _, r := range v {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
				b.WriteRune(r)
			default:
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	name := "mcp__" + clean(serverID) + "__" + clean(tool)
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

func sanitizeMCPError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return fmt.Sprintf("mcp request failed: %s", msg)
}
