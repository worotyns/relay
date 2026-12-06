package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/worotyns/relay/internal/agents"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/store"
)

const (
	// maxRunLogBytes caps a single append-only debug log so a runaway tool
	// loop cannot fill the data volume.
	maxRunLogBytes     = 8 << 20
	jobLease           = 2 * time.Minute
	leaseHeartbeat     = 30 * time.Second
	pollInterval       = 750 * time.Millisecond
	defaultMaxTokens   = 4096
	maxToolResultRunes = 24000
	// DefaultDailyCostCapUSD limits total spend per agent per UTC day when the
	// instance has no explicit daily cap.
	DefaultDailyCostCapUSD = 10.0
)

// Worker claims agent.run jobs and executes them against the configured model
// provider.
type Worker struct {
	cfg      *config.Config
	store    *store.Store
	events   *events.Service
	log      *slog.Logger
	registry *agents.Registry
	builder  *agents.ContextBuilder
	client   Completer

	id           string
	poll         time.Duration
	lease        time.Duration
	dailyCostCap float64
}

// New creates an agent worker. Run starts cfg.Workers.AgentConcurrency loops.
func New(cfg *config.Config, st *store.Store, ev *events.Service, log *slog.Logger) *Worker {
	if log == nil {
		log = slog.Default()
	}
	dailyCap := DefaultDailyCostCapUSD
	if cfg != nil && cfg.Agents.MaxCostUSDPerDay > 0 {
		dailyCap = cfg.Agents.MaxCostUSDPerDay
	}
	return &Worker{
		cfg:          cfg,
		store:        st,
		events:       ev,
		log:          log,
		registry:     agents.NewRegistry(st, ev),
		builder:      agents.NewContextBuilder(st),
		client:       NewOpenRouterClient(cfg),
		id:           "agent-worker-" + store.NewID(),
		poll:         pollInterval,
		lease:        jobLease,
		dailyCostCap: dailyCap,
	}
}

// Run blocks until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	n := 1
	if w.cfg != nil && w.cfg.Workers.AgentConcurrency > 0 {
		n = w.cfg.Workers.AgentConcurrency
	}
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			w.loop(ctx)
		}()
	}
	wg.Wait()
}

func (w *Worker) loop(ctx context.Context) {
	for ctx.Err() == nil {
		claimed, err := w.runOnce(ctx)
		if err != nil {
			w.log.Warn("agent worker claim", "error", err)
			if !sleepContext(ctx, w.poll) {
				return
			}
			continue
		}
		if !claimed {
			if !sleepContext(ctx, w.poll) {
				return
			}
		}
	}
}

// runOnce claims and processes at most one job. It returns false when the
// queue is empty.
func (w *Worker) runOnce(ctx context.Context) (bool, error) {
	job, err := w.store.ClaimJob(ctx, []string{"agent.run"}, w.id, w.lease)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	w.process(ctx, job)
	return true, nil
}

type runTokenUsage struct {
	input  int
	output int
	cost   float64
}

func (u *runTokenUsage) add(usage Usage) {
	u.input += usage.PromptTokens
	u.output += usage.CompletionTokens
	u.cost += usage.Cost
}

func (w *Worker) process(ctx context.Context, job *store.Job) {
	w.processWithBudget(ctx, ctx, job)
}

// processWithBudget runs a job using ctx for persistence and budget for the
// model/tool deadline. A synchronous subagent reuses its parent's remaining
// budget while still writing events and results with a live context.
func (w *Worker) processWithBudget(ctx context.Context, budget context.Context, job *store.Job) {
	defer func() {
		if rec := recover(); rec != nil {
			w.log.Error("agent worker panic", "error", rec)
			w.failJob(ctx, job, errors.New("internal worker error"))
		}
	}()

	var payload struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil || strings.TrimSpace(payload.RunID) == "" {
		w.failJob(ctx, job, errors.New("invalid agent.run payload"))
		return
	}

	run, err := w.store.GetRun(ctx, payload.RunID)
	if err != nil {
		w.failJob(ctx, job, fmt.Errorf("load run: %w", err))
		return
	}

	switch run.Status {
	case "cancelled", "completed", "failed":
		w.completeJob(ctx, job)
		return
	case "running", "waiting_for_tool":
		// The job was reclaimed while its run had already started. Re-running
		// could duplicate a published reply, so fail the run without publishing.
		w.finishFailed(ctx, job, run, "interrupted",
			"The run was interrupted and was not retried to avoid duplicate output.", runTokenUsage{})
		return
	case "queued":
		// continue
	default:
		w.completeJob(ctx, job)
		return
	}

	if err := w.store.MarkRunRunning(ctx, run.ID); err != nil {
		fresh, getErr := w.store.GetRun(ctx, run.ID)
		if getErr == nil && fresh.Status == "queued" {
			w.failJob(ctx, job, fmt.Errorf("mark run running: %w", err))
			return
		}
		// Another worker owns it or it finished; this job is stale.
		w.completeJob(ctx, job)
		return
	}

	stopLease := w.keepLease(ctx, job.ID)
	defer stopLease()

	run, err = w.store.GetRun(ctx, run.ID)
	if err != nil {
		w.failJob(ctx, job, fmt.Errorf("reload run: %w", err))
		return
	}
	agent, err := w.store.AgentByID(ctx, run.AgentID)
	if err != nil {
		w.finishFailed(ctx, job, run, "agent_missing", "Agent definition was not found.", runTokenUsage{})
		return
	}
	if !agent.Enabled {
		w.finishFailed(ctx, job, run, "agent_disabled", "Agent is disabled.", runTokenUsage{})
		return
	}
	space, err := w.store.SpaceByID(ctx, run.SpaceID)
	if err != nil {
		w.finishFailed(ctx, job, run, "space_missing", "Space was not found.", runTokenUsage{})
		return
	}
	if space.ArchivedAt != nil {
		w.finishFailed(ctx, job, run, "space_archived", "The Space is archived.", runTokenUsage{})
		return
	}

	w.emit(ctx, "agent.started", run.SpaceID, agent.UserID, map[string]any{
		"run_id":   run.ID,
		"agent_id": agent.ID,
		"post_id":  valueOrEmpty(run.TriggerPostID),
	})
	w.addEvent(ctx, run.ID, "started", map[string]any{
		"model": agent.Model,
		"depth": run.Depth,
	})

	daily, err := w.store.AgentDailyCost(ctx, agent.ID)
	if err != nil {
		w.log.Warn("agent daily cost", "agent_id", agent.ID, "error", err)
		daily = 0
	}
	if w.dailyCostCap > 0 && daily >= w.dailyCostCap {
		w.finishFailed(ctx, job, run, "cost_limit", "The agent has reached its daily cost limit.", runTokenUsage{})
		return
	}

	prompt, err := w.builder.Build(ctx, agent, run)
	if err != nil {
		w.finishFailed(ctx, job, run, "context_failed", "Could not build the run context.", runTokenUsage{})
		return
	}
	w.runLog(run.ID, "run start agent=@%s model=%s trigger_post=%s trigger_comment=%s\n--- system ---\n%s\n--- user ---\n%s",
		agent.Username, run.Model, valueOrEmpty(run.TriggerPostID), valueOrEmpty(run.TriggerComment),
		truncateRunes(prompt.System, 200000), truncateRunes(prompt.User, 200000))

	maxDepth := 2
	if w.cfg != nil && w.cfg.Agents.MaxAgentDepth > 0 {
		maxDepth = w.cfg.Agents.MaxAgentDepth
	}
	cc := agents.CallContext{
		ActorID:          agent.UserID,
		IsAgent:          true,
		AgentID:          agent.ID,
		SpaceID:          run.SpaceID,
		AgentDepth:       run.Depth,
		MaxAgentDepth:    maxDepth,
		RunID:            run.ID,
		AgentPermissions: string(agent.ToolPermissions),
		TriggerPostID:    valueOrEmpty(run.TriggerPostID),
		TriggerCommentID: valueOrEmpty(run.TriggerComment),
	}
	tools, err := w.registry.AllowedTools(ctx, cc)
	if err != nil {
		w.finishFailed(ctx, job, run, "forbidden", "The agent is not permitted to act in this Space.", runTokenUsage{})
		return
	}
	functions := agents.OpenAI(tools)
	mcpFunctions, mcpBindings := w.loadMCPTools(ctx, run, agent)
	functions = append(functions, mcpFunctions...)

	model := strings.TrimSpace(run.Model)
	if model == "" {
		model = strings.TrimSpace(agent.Model)
	}
	if model == "" && w.cfg != nil {
		model = w.cfg.Agents.DefaultModel
	}
	maxTokens, temperature := agentModelOptions(agent)
	maxIterations := 8
	runtimeLimit := 120 * time.Second
	maxCost := 0.25
	if w.cfg != nil {
		if w.cfg.Agents.MaxIterations > 0 {
			maxIterations = w.cfg.Agents.MaxIterations
		}
		if w.cfg.Agents.MaxRuntimeSeconds > 0 {
			runtimeLimit = time.Duration(w.cfg.Agents.MaxRuntimeSeconds) * time.Second
		}
		if w.cfg.Agents.MaxCostUSDPerRun > 0 {
			maxCost = w.cfg.Agents.MaxCostUSDPerRun
		}
	}

	runCtx, cancel := context.WithTimeout(budget, runtimeLimit)
	defer cancel()

	messages := []ChatMessage{
		{Role: "system", Content: prompt.System},
		{Role: "user", Content: prompt.User},
	}
	usage := runTokenUsage{}
	toolsDisabled := false
	var draftPostID, draftCommentID *string

	for iteration := 0; iteration < maxIterations; iteration++ {
		if w.parentStopped(ctx, run) {
			w.finishFailed(ctx, job, run, "parent_finished",
				"The parent run finished before this subagent completed.", usage)
			return
		}
		if w.cancelled(ctx, run.ID) {
			w.finishCancelled(ctx, job, run, usage)
			return
		}
		if runCtx.Err() != nil {
			if ctx.Err() != nil {
				w.finishCancelled(ctx, job, run, usage)
			} else {
				w.finishFailed(ctx, job, run, "runtime_limit", "The run exceeded its time limit.", usage)
			}
			return
		}

		req := &ChatRequest{
			Model:       model,
			Messages:    messages,
			MaxTokens:   maxTokens,
			Temperature: temperature,
		}
		if !toolsDisabled && len(functions) > 0 {
			req.Tools = functions
			req.ToolChoice = "auto"
		}

		w.logRequest(run.ID, iteration, req)
		resp, err := w.client.Complete(runCtx, req)
		if errors.Is(err, ErrToolsUnsupported) && len(req.Tools) > 0 {
			toolsDisabled = true
			w.addEvent(ctx, run.ID, "message", map[string]any{
				"role": "system",
				"note": "provider does not support tools; falling back to chat-only",
			})
			continue
		}
		if err != nil {
			if runCtx.Err() != nil {
				if ctx.Err() != nil {
					w.finishCancelled(ctx, job, run, usage)
				} else {
					w.finishFailed(ctx, job, run, "runtime_limit", "The run exceeded its time limit.", usage)
				}
				return
			}
			if ctx.Err() != nil {
				w.finishCancelled(ctx, job, run, usage)
				return
			}
			code, msg := providerFailure(err)
			w.finishFailed(ctx, job, run, code, msg, usage)
			return
		}

		usage.add(resp.Usage)
		w.logResponse(run.ID, iteration, resp)
		if maxCost > 0 && usage.cost > maxCost {
			w.finishFailed(ctx, job, run, "cost_limit", "The run exceeded its cost limit.", usage)
			return
		}
		if w.dailyCostCap > 0 && daily+usage.cost > w.dailyCostCap {
			w.finishFailed(ctx, job, run, "cost_limit", "The agent exceeded its daily cost limit.", usage)
			return
		}
		if len(resp.Choices) == 0 {
			w.finishFailed(ctx, job, run, "empty_response", "The model returned no message.", usage)
			return
		}

		choice := resp.Choices[0]
		messagePayload := map[string]any{
			"role":      "assistant",
			"iteration": iteration,
		}
		if content := strings.TrimSpace(choice.Message.Content); content != "" {
			messagePayload["content"] = truncateRunes(content, 2000)
		}
		if len(choice.Message.ToolCalls) > 0 {
			names := make([]string, 0, len(choice.Message.ToolCalls))
			for _, tc := range choice.Message.ToolCalls {
				names = append(names, tc.Function.Name)
			}
			messagePayload["tool_calls"] = names
		}
		w.addEvent(ctx, run.ID, "message", messagePayload)

		if len(choice.Message.ToolCalls) > 0 && !toolsDisabled && len(functions) > 0 {
			messages = append(messages, ChatMessage{
				Role:      "assistant",
				Content:   choice.Message.Content,
				ToolCalls: choice.Message.ToolCalls,
			})
			for _, call := range choice.Message.ToolCalls {
				if w.cancelled(ctx, run.ID) {
					w.finishCancelled(ctx, job, run, usage)
					return
				}
				if runCtx.Err() != nil {
					if ctx.Err() != nil {
						w.finishCancelled(ctx, job, run, usage)
					} else {
						w.finishFailed(ctx, job, run, "runtime_limit", "The run exceeded its time limit.", usage)
					}
					return
				}
				name := call.Function.Name
				rawArgs := json.RawMessage(call.Function.Arguments)
				if len(bytes.TrimSpace(rawArgs)) == 0 {
					rawArgs = json.RawMessage(`{}`)
				}
				w.runLog(run.ID, "tool call %s args=%s", name, truncateRunes(call.Function.Arguments, 32000))
				w.addEvent(ctx, run.ID, "tool_call", map[string]any{
					"tool": name,
					"args": truncateRunes(call.Function.Arguments, 1500),
				})
				started := time.Now()
				result := agents.Result{}
				mcpServer := ""
				if binding, ok := mcpBindings[name]; ok {
					mcpServer = binding.serverID
					result = w.executeMCPTool(ctx, run, binding, rawArgs)
				} else if name == agents.ToolMailPrepare && (draftPostID != nil || draftCommentID != nil) {
					result = agents.Result{OK: false, Error: &agents.Error{
						Code: "conflict", Message: "An email draft was already prepared in this run.",
					}}
				} else {
					result = w.registry.Execute(ctx, cc, name, rawArgs)
				}
				if result.OK && name == agents.ToolAgentsInvoke {
					if data, ok := result.Data.(map[string]any); ok {
						if childRunID, _ := data["run_id"].(string); childRunID != "" {
							result = w.awaitSubagent(ctx, runCtx, run, childRunID)
						}
					}
				}
				payload := map[string]any{
					"tool":        name,
					"ok":          result.OK,
					"error_code":  errorCode(result),
					"duration_ms": time.Since(started).Milliseconds(),
				}
				if mcpServer != "" {
					payload["mcp_server"] = mcpServer
				}
				w.addEvent(ctx, run.ID, "tool_result", payload)
				if name == agents.ToolMailPrepare && result.OK {
					if data, ok := result.Data.(map[string]any); ok {
						draftPostID = resultStringPointer(data["post_id"])
						draftCommentID = resultStringPointer(data["comment_id"])
					}
				}
				resultJSON, err := json.Marshal(result)
				w.runLog(run.ID, "tool result %s %s", name, truncateRunes(string(resultJSON), 64000))
				if err != nil {
					resultJSON = []byte(`{"ok":false,"error":{"code":"internal","message":"Internal error."}}`)
				}
				messages = append(messages, ChatMessage{
					Role:       "tool",
					Name:       name,
					ToolCallID: call.ID,
					Content:    truncateRunes(string(resultJSON), maxToolResultRunes),
				})
			}
			continue
		}

		content := strings.TrimSpace(choice.Message.Content)
		if content == "" {
			w.finishFailed(ctx, job, run, "empty_response", "The model returned an empty message.", usage)
			return
		}
		if w.cancelled(ctx, run.ID) {
			w.finishCancelled(ctx, job, run, usage)
			return
		}
		w.publish(ctx, job, run, agent, content, usage, maxDepth, draftPostID, draftCommentID)
		return
	}

	w.finishFailed(ctx, job, run, "iteration_limit", "The run reached its iteration limit without a final message.", usage)
}

// publish creates the agent's reply exactly once for this worker attempt and
// completes the run.
func (w *Worker) publish(ctx context.Context, job *store.Job, run *store.AgentRun, agent *store.Agent,
	content string, usage runTokenUsage, maxDepth int, draftPostID, draftCommentID *string) {
	fresh, err := w.store.GetRun(ctx, run.ID)
	if err != nil || fresh.Status != "running" {
		if err == nil && fresh.Status == "cancelled" {
			w.finishCancelled(ctx, job, run, usage)
		} else {
			w.completeJob(ctx, job)
		}
		return
	}

	// Child runs are internal: keep their output in the run history instead of
	// posting every delegated answer into the human thread. Only the top-level
	// run publishes one visible reply.
	if run.Depth > 0 || run.ParentRunID != nil {
		w.addEvent(ctx, run.ID, "output", map[string]any{
			"content": truncateRunes(content, 20000),
		})
		w.completeRun(ctx, job, run, agent, "", "", usage)
		return
	}

	depth := run.Depth + 1
	var resultPost, resultComment string

	// mail.prepare already created the visible stream item and email card.
	// Publishing the model's final summary too would duplicate the reply.
	if draftPostID != nil || draftCommentID != nil {
		w.addEvent(ctx, run.ID, "output", map[string]any{
			"content": truncateRunes(content, 20000),
		})
		if draftPostID != nil {
			resultPost = *draftPostID
		}
		if draftCommentID != nil {
			resultComment = *draftCommentID
		}
		w.completeRun(ctx, job, run, agent, resultPost, resultComment, usage)
		return
	}

	if run.TriggerPostID != nil && strings.TrimSpace(*run.TriggerPostID) != "" {
		body := truncateRunes(content, 10000)
		var parentID *string
		if run.TriggerComment != nil && strings.TrimSpace(*run.TriggerComment) != "" {
			parentID = run.TriggerComment
		}
		comment, err := w.store.CreateComment(ctx, store.CreateCommentInput{
			PostID:        *run.TriggerPostID,
			AuthorID:      agent.UserID,
			ParentID:      parentID,
			Content:       body,
			AgentDepth:    depth,
			MaxAgentDepth: maxDepth,
		})
		if err != nil {
			w.finishFailed(ctx, job, run, "publish_failed", "The reply could not be published.", usage)
			return
		}
		resultComment = comment.ID
		w.emit(ctx, "comment.created", run.SpaceID, agent.UserID, map[string]any{
			"post_id": *run.TriggerPostID,
			"comment": comment,
		})
	} else {
		body := truncateRunes(content, 20000)
		post, err := w.store.CreatePost(ctx, store.CreatePostInput{
			SpaceID:        run.SpaceID,
			AuthorID:       agent.UserID,
			Content:        body,
			IdempotencyKey: "agent-run:" + run.ID,
			AgentDepth:     depth,
			MaxAgentDepth:  maxDepth,
		})
		if err != nil {
			w.finishFailed(ctx, job, run, "publish_failed", "The reply could not be published.", usage)
			return
		}
		resultPost = post.ID
		w.emit(ctx, "post.created", run.SpaceID, agent.UserID, post)
	}

	w.completeRun(ctx, job, run, agent, resultPost, resultComment, usage)
}

func resultStringPointer(value any) *string {
	switch v := value.(type) {
	case *string:
		if v != nil && strings.TrimSpace(*v) != "" {
			return v
		}
	case string:
		if strings.TrimSpace(v) != "" {
			copy := v
			return &copy
		}
	case json.Number:
		text := v.String()
		return &text
	}
	return nil
}

// parentStopped prevents an orphaned child from continuing after its parent
// run has already finished, failed or been cancelled.
func (w *Worker) parentStopped(ctx context.Context, run *store.AgentRun) bool {
	if run.ParentRunID == nil || strings.TrimSpace(*run.ParentRunID) == "" {
		return false
	}
	parent, err := w.store.GetRun(ctx, *run.ParentRunID)
	if err != nil {
		return false
	}
	switch parent.Status {
	case "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

// awaitSubagent runs a delegated child to completion and returns its final
// answer as the tool result. It tries to execute the queued child job itself so
// a single-worker deployment cannot deadlock waiting for a second worker.
func (w *Worker) awaitSubagent(ctx context.Context, budget context.Context, parent *store.AgentRun, childRunID string) agents.Result {
	const pollEvery = 200 * time.Millisecond
	for {
		if job, err := w.store.ClaimJobForRun(ctx, childRunID, w.id, w.lease); err == nil {
			w.processWithBudget(ctx, budget, job)
		} else if !errors.Is(err, store.ErrNotFound) {
			w.log.Warn("claim subagent job", "run_id", childRunID, "error", err)
			return subagentErrorResult("internal", "Could not start the subagent run.")
		}

		child, err := w.store.GetRun(ctx, childRunID)
		if err != nil {
			w.log.Warn("load subagent run", "run_id", childRunID, "error", err)
			return subagentErrorResult("internal", "Could not load the subagent run.")
		}
		switch child.Status {
		case "completed":
			return w.subagentOutput(ctx, child)
		case "failed":
			message := "The subagent failed."
			if child.ErrorMessage != nil && strings.TrimSpace(*child.ErrorMessage) != "" {
				message = truncateRunes(*child.ErrorMessage, 500)
			}
			return subagentErrorResult("subagent_failed", message)
		case "cancelled":
			return subagentErrorResult("subagent_cancelled", "The subagent was cancelled.")
		}

		if w.cancelled(ctx, parent.ID) {
			w.cancelDetached(ctx, childRunID)
			return subagentErrorResult("subagent_cancelled", "The parent run was cancelled.")
		}

		select {
		case <-budget.Done():
			w.cancelDetached(ctx, childRunID)
			return subagentErrorResult("subagent_timeout",
				"The subagent did not finish within the run time limit.")
		case <-time.After(pollEvery):
		}
	}
}

func (w *Worker) subagentOutput(ctx context.Context, child *store.AgentRun) agents.Result {
	output := ""
	if event, err := w.store.LatestRunEvent(ctx, child.ID, "output"); err == nil {
		var payload struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(event.Payload, &payload) == nil {
			output = strings.TrimSpace(payload.Content)
		}
	}
	if output == "" {
		output = "(the subagent finished without a text answer)"
	}
	return agents.Result{OK: true, Data: map[string]any{
		"run_id":        child.ID,
		"agent":         child.AgentUsername,
		"status":        child.Status,
		"output":        truncateRunes(output, 18000),
		"cost_usd":      child.CostUSD,
		"input_tokens":  child.InputTokens,
		"output_tokens": child.OutputTokens,
	}}
}

func subagentErrorResult(code, message string) agents.Result {
	return agents.Result{OK: false, Error: &agents.Error{Code: code, Message: message}}
}

func (w *Worker) cancelDetached(ctx context.Context, runID string) {
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := w.store.CancelRun(detached, runID); err != nil && !errors.Is(err, store.ErrNotFound) {
		w.log.Warn("cancel subagent run", "run_id", runID, "error", err)
	}
}

func (w *Worker) logRequest(runID string, iteration int, req *ChatRequest) {
	raw, _ := json.Marshal(req.Messages)
	names := make([]string, 0, len(req.Tools))
	for _, tool := range req.Tools {
		names = append(names, tool.Function.Name)
	}
	w.runLog(runID, "LLM request iteration=%d tools=%v messages=%s", iteration, names,
		truncateRunes(string(raw), 200000))
}

func (w *Worker) logResponse(runID string, iteration int, resp *ChatResponse) {
	if resp == nil {
		return
	}
	for _, choice := range resp.Choices {
		calls := make([]string, 0, len(choice.Message.ToolCalls))
		for _, call := range choice.Message.ToolCalls {
			calls = append(calls, call.Function.Name+"("+call.Function.Arguments+")")
		}
		w.runLog(runID, "LLM response iteration=%d content=%s tool_calls=%v finish=%s usage=%+v",
			iteration, truncateRunes(choice.Message.Content, 100000), calls, choice.FinishReason, resp.Usage)
	}
}

func (w *Worker) runLog(runID, format string, args ...any) {
	if w.cfg == nil || w.cfg.DataDir == "" || runID == "" {
		return
	}
	dir := filepath.Join(w.cfg.DataDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dir, filepath.Base(runID)+".log")
	if info, err := os.Stat(path); err == nil && info.Size() >= maxRunLogBytes {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf(format, args...))
}

func (w *Worker) completeRun(ctx context.Context, job *store.Job, run *store.AgentRun,
	agent *store.Agent, resultPost, resultComment string, usage runTokenUsage) {
	if err := w.store.FinishRun(ctx, run.ID, "completed", resultPost, resultComment, "",
		usage.input, usage.output, usage.cost); err != nil {
		w.log.Error("finish agent run", "run_id", run.ID, "error", err)
	}
	w.addEvent(ctx, run.ID, "finished", map[string]any{
		"status":            "completed",
		"input_tokens":      usage.input,
		"output_tokens":     usage.output,
		"cost_usd":          usage.cost,
		"result_post_id":    resultPost,
		"result_comment_id": resultComment,
	})
	w.runLog(run.ID, "run completed result_post=%s result_comment=%s cost=%.6f tokens=%d/%d",
		resultPost, resultComment, usage.cost, usage.input, usage.output)
	w.recordCost(ctx, run.ID, "")
	w.emit(ctx, "agent.completed", run.SpaceID, agent.UserID, map[string]any{
		"run_id":   run.ID,
		"agent_id": agent.ID,
		"status":   "completed",
		"cost_usd": usage.cost,
	})
	w.completeJob(ctx, job)
}

func (w *Worker) finishFailed(ctx context.Context, job *store.Job, run *store.AgentRun, code, message string, usage runTokenUsage) {
	message = safeMessage(message)
	if w.cancelled(ctx, run.ID) {
		w.finishCancelled(ctx, job, run, usage)
		return
	}
	if err := w.store.FinishRun(ctx, run.ID, "failed", "", "", message,
		usage.input, usage.output, usage.cost); err != nil {
		w.log.Error("fail agent run", "run_id", run.ID, "error", err)
	}
	w.runLog(run.ID, "run failed code=%s message=%s", code, message)
	w.addEvent(ctx, run.ID, "error", map[string]any{"code": code, "message": message})
	w.addEvent(ctx, run.ID, "finished", map[string]any{
		"status":       "failed",
		"error_code":   code,
		"input_tokens": usage.input, "output_tokens": usage.output, "cost_usd": usage.cost,
	})
	w.recordCost(ctx, run.ID, code)
	w.emit(ctx, "agent.failed", run.SpaceID, "", map[string]any{
		"run_id":     run.ID,
		"agent_id":   run.AgentID,
		"error_code": code,
	})
	w.log.Warn("agent run failed", "run_id", run.ID, "agent_id", run.AgentID, "error_code", code)
	w.completeJob(ctx, job)
}

func (w *Worker) finishCancelled(ctx context.Context, job *store.Job, run *store.AgentRun, usage runTokenUsage) {
	if err := w.store.FinishRun(ctx, run.ID, "cancelled", "", "", "",
		usage.input, usage.output, usage.cost); err != nil {
		w.log.Error("cancel agent run", "run_id", run.ID, "error", err)
	}
	w.runLog(run.ID, "run cancelled")
	w.addEvent(ctx, run.ID, "finished", map[string]any{
		"status":       "cancelled",
		"input_tokens": usage.input, "output_tokens": usage.output, "cost_usd": usage.cost,
	})
	w.recordCost(ctx, run.ID, "")
	w.emit(ctx, "agent.completed", run.SpaceID, "", map[string]any{
		"run_id":   run.ID,
		"agent_id": run.AgentID,
		"status":   "cancelled",
		"cost_usd": usage.cost,
	})
	w.completeJob(ctx, job)
}

func (w *Worker) cancelled(ctx context.Context, runID string) bool {
	run, err := w.store.GetRun(ctx, runID)
	return err == nil && run.Status == "cancelled"
}

func (w *Worker) keepLease(ctx context.Context, jobID string) func() {
	leaseCtx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(leaseHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				if err := w.store.ExtendLease(ctx, jobID, w.lease); err != nil {
					w.log.Warn("extend job lease", "job_id", jobID, "error", err)
				}
			}
		}
	}()
	return cancel
}

func (w *Worker) emit(ctx context.Context, eventType, spaceID, actorID string, payload any) {
	if w.events == nil {
		return
	}
	if _, err := w.events.Emit(ctx, eventType, spaceID, actorID, payload); err != nil {
		w.log.Warn("emit agent event", "type", eventType, "error", err)
	}
}

func (w *Worker) addEvent(ctx context.Context, runID, eventType string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	if err := w.store.AddRunEvent(ctx, runID, eventType, string(raw)); err != nil {
		w.log.Warn("add agent run event", "run_id", runID, "type", eventType, "error", err)
	}
}

func (w *Worker) recordCost(ctx context.Context, runID, errorCode string) {
	if err := w.store.RecordRunCost(ctx, runID, errorCode); err != nil {
		w.log.Warn("record llm cost", "run_id", runID, "error", err)
	}
}

func (w *Worker) completeJob(ctx context.Context, job *store.Job) {
	if err := w.store.CompleteJob(ctx, job.ID); err != nil {
		w.log.Warn("complete agent job", "job_id", job.ID, "error", err)
	}
}

func (w *Worker) failJob(ctx context.Context, job *store.Job, cause error) {
	retry, err := w.store.FailJob(ctx, job.ID, cause)
	if err != nil {
		w.log.Warn("fail agent job", "job_id", job.ID, "error", err)
		return
	}
	w.log.Warn("agent job failed", "job_id", job.ID, "retry", retry)
}

func providerFailure(err error) (string, string) {
	var pe *ProviderError
	if errors.As(err, &pe) {
		code := pe.Code
		if code == "" {
			code = "provider_error"
		}
		return code, pe.Message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "runtime_limit", "The run exceeded its time limit."
	}
	return "provider_error", "The model request failed."
}

func agentModelOptions(agent *store.Agent) (int, *float64) {
	maxTokens := defaultMaxTokens
	var temperature *float64
	if agent == nil || len(agent.Config) == 0 {
		return maxTokens, temperature
	}
	var cfg struct {
		MaxTokens   int      `json:"max_tokens"`
		Temperature *float64 `json:"temperature"`
	}
	if err := json.Unmarshal(agent.Config, &cfg); err != nil {
		return maxTokens, temperature
	}
	if cfg.MaxTokens >= 256 && cfg.MaxTokens <= 8192 {
		maxTokens = cfg.MaxTokens
	}
	if cfg.Temperature != nil && *cfg.Temperature >= 0 && *cfg.Temperature <= 2 {
		temperature = cfg.Temperature
	}
	return maxTokens, temperature
}

func errorCode(r agents.Result) string {
	if r.OK || r.Error == nil {
		return ""
	}
	return r.Error.Code
}

func valueOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func safeMessage(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return truncateRunes(s, 400)
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
