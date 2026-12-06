package agents

import (
	"context"
	"encoding/json"
	"errors"
	netmail "net/mail"
	"sort"
	"strings"

	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/store"
)

// CallContext describes who is calling a tool and what they may do.
//
// Agent calls set IsAgent, AgentID, SpaceID (the run's Space) and AgentDepth.
// Human/MCP calls set ActorID, IsInstanceAdmin and the API token Scopes.
type CallContext struct {
	ActorID          string
	IsAgent          bool
	AgentID          string
	SpaceID          string
	IsInstanceAdmin  bool
	Scopes           []string
	AgentDepth       int
	MaxAgentDepth    int
	RunID            string
	AgentPermissions string
	TriggerPostID    string
	TriggerCommentID string
}

func (cc CallContext) hasScope(scope string) bool {
	if scope == "" {
		return true
	}
	for _, s := range cc.Scopes {
		if s == scope || s == "*" {
			return true
		}
	}
	return false
}

// Registry executes and authorizes native Relay tools.
type Registry struct {
	store  *store.Store
	events *events.Service
}

// NewRegistry creates a registry. ev may be nil, in which case tool writes are
// still persisted but no realtime events are emitted.
func NewRegistry(st *store.Store, ev *events.Service) *Registry {
	return &Registry{store: st, events: ev}
}

// Execute validates arguments and runs one tool for the given caller.
func (r *Registry) Execute(ctx context.Context, cc CallContext, name string, rawArgs json.RawMessage) Result {
	tool, known := Definition(name)
	if !known {
		return failResult("unknown_tool", "Unknown tool.")
	}
	if cc.ActorID == "" {
		return failResult("unauthorized", "Authentication required.")
	}
	args, err := ValidateArguments(tool.Parameters, rawArgs)
	if err != nil {
		return failResult("invalid_arguments", err.Error())
	}

	switch name {
	case ToolTimelineList:
		return r.timelineList(ctx, cc, args)
	case ToolPostGet:
		return r.postGet(ctx, cc, args)
	case ToolPostCreate:
		return r.postCreate(ctx, cc, args)
	case ToolCommentCreate:
		return r.commentCreate(ctx, cc, args)
	case ToolCommentsList:
		return r.commentsList(ctx, cc, args)
	case ToolSpacesList:
		return r.spacesList(ctx, cc)
	case ToolSpacesGet:
		return r.spacesGet(ctx, cc, args)
	case ToolMentionsList:
		return r.mentionsList(ctx, cc, args)
	case ToolAgentsList:
		return r.agentsList(ctx, cc)
	case ToolAgentsInvoke:
		return r.agentsInvoke(ctx, cc, args)
	case ToolArtifactsList:
		return r.artifactsList(ctx, cc, args)
	case ToolArtifactsGet:
		return r.artifactsGet(ctx, cc, args)
	case ToolCollectionsList:
		return r.collectionsList(ctx, cc, args)
	case ToolCollectionsGet:
		return r.collectionsGet(ctx, cc, args)
	case ToolCollectionsCreate:
		return r.collectionsCreate(ctx, cc, args)
	case ToolCollectionsUpdate:
		return r.collectionsUpdate(ctx, cc, args)
	case ToolCollectionsAdd:
		return r.collectionsAdd(ctx, cc, args)
	case ToolCollectionsQuery:
		return r.collectionsQuery(ctx, cc, args)
	case ToolMailPrepare:
		return r.mailPrepare(ctx, cc, args)
	default:
		return failResult("unknown_tool", "Unknown tool.")
	}
}

// AllowedTools returns the tools available to the caller. For agents this
// intersects the Space assignment, enabled flag and tool allowlist. For MCP
// tokens it filters write tools by scope.
func (r *Registry) AllowedTools(ctx context.Context, cc CallContext) ([]Tool, error) {
	if cc.ActorID == "" {
		return nil, store.ErrForbidden
	}
	if !cc.IsAgent {
		out := make([]Tool, 0, len(catalog))
		for _, t := range catalog {
			if t.Write && !cc.hasScope(t.Scope) {
				continue
			}
			out = append(out, t)
		}
		return out, nil
	}

	if cc.AgentID == "" || cc.SpaceID == "" {
		return nil, store.ErrForbidden
	}
	enabled, perms, err := r.store.SpaceAgentEnabled(ctx, cc.SpaceID, cc.AgentID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, store.ErrForbidden
	}
	allow := agentAllowedSet(effectivePermissions(perms, cc.AgentPermissions))
	out := make([]Tool, 0, len(catalog))
	for _, t := range catalog {
		if allow[t.Name] {
			out = append(out, t)
		}
	}
	return out, nil
}

// agentAllowedSet parses space_agents.tool_permissions_json. Missing, empty or
// malformed "allow" lists fall back to the default set; a malformed document
// fails closed.
func agentAllowedSet(perms string) map[string]bool {
	perms = strings.TrimSpace(perms)
	if perms == "" || perms == "{}" || perms == "null" {
		return setOf(DefaultAgentToolNames())
	}
	var doc struct {
		Allow []string `json:"allow"`
	}
	if err := json.Unmarshal([]byte(perms), &doc); err != nil {
		return map[string]bool{}
	}
	if len(doc.Allow) == 0 {
		return setOf(DefaultAgentToolNames())
	}
	out := map[string]bool{}
	for _, name := range doc.Allow {
		if IsKnownTool(name) {
			out[name] = true
		}
	}
	return out
}

func effectivePermissions(spacePermissions, agentPermissions string) string {
	spacePermissions = strings.TrimSpace(spacePermissions)
	if spacePermissions == "" || spacePermissions == "{}" || spacePermissions == "null" {
		return agentPermissions
	}
	return spacePermissions
}

func setOf(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// Authorization -------------------------------------------------------------

// authorize checks Space read/write access and the tool allowlist.
func (r *Registry) authorize(ctx context.Context, cc CallContext, toolName, spaceID string, write bool) *Error {
	if cc.ActorID == "" {
		return &Error{Code: "unauthorized", Message: "Authentication required."}
	}
	if cc.IsAgent {
		if cc.AgentID == "" || spaceID == "" {
			return &Error{Code: "forbidden", Message: "Agent is not assigned to this Space."}
		}
		agent, err := r.store.AgentByID(ctx, cc.AgentID)
		if err != nil || !agent.Enabled {
			return &Error{Code: "forbidden", Message: "Agent is disabled."}
		}
		enabled, perms, err := r.store.SpaceAgentEnabled(ctx, spaceID, cc.AgentID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return &Error{Code: "forbidden", Message: "Agent is not assigned to this Space."}
			}
			return &Error{Code: "internal", Message: "Space permission check failed."}
		}
		if !enabled {
			return &Error{Code: "forbidden", Message: "Agent is not enabled in this Space."}
		}
		if !agentAllowedSet(effectivePermissions(perms, cc.AgentPermissions))[toolName] {
			return &Error{Code: "forbidden", Message: "Tool is not permitted for this agent in this Space."}
		}
		return nil
	}

	// Human users share read visibility for all Spaces; writes require a
	// member/admin role. Archived Spaces are blocked for non-admins to mirror
	// the REST handlers.
	if spaceID != "" {
		sp, err := r.store.SpaceByID(ctx, spaceID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return &Error{Code: "not_found", Message: "Space not found."}
			}
			return &Error{Code: "internal", Message: "Space lookup failed."}
		}
		if sp.ArchivedAt != nil && !cc.IsInstanceAdmin {
			return &Error{Code: "forbidden", Message: "This Space is archived."}
		}
		if write && !cc.IsInstanceAdmin {
			role, err := r.store.MemberRole(ctx, spaceID, cc.ActorID)
			if err != nil {
				return &Error{Code: "internal", Message: "Space permission check failed."}
			}
			if role != "admin" && role != "member" {
				return &Error{Code: "forbidden", Message: "You do not have write access to this Space."}
			}
		}
	} else if write {
		return &Error{Code: "forbidden", Message: "A target Space is required."}
	}
	if write {
		tool, _ := Definition(toolName)
		if !cc.hasScope(tool.Scope) {
			return &Error{Code: "forbidden", Message: "Token is missing the " + tool.Scope + " scope."}
		}
	}
	return nil
}

// Tool implementations ------------------------------------------------------

func (r *Registry) timelineList(ctx context.Context, cc CallContext, args map[string]any) Result {
	limit := intArg(args, "limit", 20)
	if limit < 1 || limit > 50 {
		limit = 20
	}
	tag := strings.TrimSpace(strArg(args, "tag"))

	cursor, err := store.DecodeCursor(strArg(args, "cursor"))
	if err != nil {
		return failResult("invalid_arguments", "Invalid cursor.")
	}

	var spaceID *string
	if slug := strings.TrimSpace(strArg(args, "space_slug")); slug != "" {
		sp, e := r.spaceBySlug(ctx, slug, cc.ActorID)
		if e != nil {
			return failResult(e.Code, e.Message)
		}
		if e := r.authorize(ctx, cc, ToolTimelineList, sp.ID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		spaceID = &sp.ID
	} else if cc.IsAgent {
		if cc.SpaceID == "" {
			return failResult("forbidden", "Agent is not assigned to this Space.")
		}
		if e := r.authorize(ctx, cc, ToolTimelineList, cc.SpaceID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		spaceID = &cc.SpaceID
	}

	posts, next, err := r.store.ListPosts(ctx, cc.ActorID, spaceID, tag, limit, cursor, boolArg(args, "archived"))
	if err != nil {
		return failResultFrom(err)
	}
	out := map[string]any{"items": posts, "next_cursor": nil}
	if next != nil {
		out["next_cursor"] = next.Encode()
	}
	return okResult(out)
}

func (r *Registry) postGet(ctx context.Context, cc CallContext, args map[string]any) Result {
	postID := strings.TrimSpace(strArg(args, "post_id"))
	post, err := r.store.GetPost(ctx, postID, cc.ActorID)
	if err != nil {
		return failResultFrom(err)
	}
	if e := r.authorize(ctx, cc, ToolPostGet, post.Space.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	if boolArg(args, "include_comments") {
		thread, err := r.store.GetThread(ctx, postID, cc.ActorID)
		if err != nil {
			return failResultFrom(err)
		}
		thread.Comments = trimComments(thread.Comments, 100)
		return okResult(thread)
	}
	return okResult(post)
}

func (r *Registry) commentsList(ctx context.Context, cc CallContext, args map[string]any) Result {
	postID := strings.TrimSpace(strArg(args, "post_id"))
	post, err := r.store.GetPost(ctx, postID, cc.ActorID)
	if err != nil {
		return failResultFrom(err)
	}
	if e := r.authorize(ctx, cc, ToolCommentsList, post.Space.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	comments, err := r.store.ListComments(ctx, postID, cc.ActorID)
	if err != nil {
		return failResultFrom(err)
	}
	limit := intArg(args, "limit", 50)
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := intArg(args, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	flat := []store.Comment{}
	walkComments(comments, func(c store.Comment) {
		c.Replies = nil
		flat = append(flat, c)
	})
	total := len(flat)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := flat[offset:end]
	if page == nil {
		page = []store.Comment{}
	}
	return okResult(map[string]any{
		"items":    page,
		"total":    total,
		"offset":   offset,
		"has_more": end < total,
	})
}

func (r *Registry) postCreate(ctx context.Context, cc CallContext, args map[string]any) Result {
	slug := strings.TrimSpace(strArg(args, "space_slug"))
	sp, e := r.spaceBySlug(ctx, slug, cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolPostCreate, sp.ID, true); e != nil {
		return failResult(e.Code, e.Message)
	}

	post, err := r.store.CreatePost(ctx, store.CreatePostInput{
		SpaceID:       sp.ID,
		AuthorID:      cc.ActorID,
		Content:       strArg(args, "content"),
		TagSlugs:      stringSliceArg(args, "tag_slugs"),
		AgentDepth:    agentDepth(cc),
		MaxAgentDepth: maxDepth(cc),
	})
	if err != nil {
		return failResultFrom(err)
	}
	r.emit(ctx, "post.created", sp.ID, cc.ActorID, post)
	return okResult(post)
}

func (r *Registry) commentCreate(ctx context.Context, cc CallContext, args map[string]any) Result {
	if cc.IsAgent {
		return failResult("forbidden", "Agents publish their final message automatically; relay.comment.create is not available to agents.")
	}
	postID := strings.TrimSpace(strArg(args, "post_id"))
	post, err := r.store.GetPost(ctx, postID, cc.ActorID)
	if err != nil {
		return failResultFrom(err)
	}
	if e := r.authorize(ctx, cc, ToolCommentCreate, post.Space.ID, true); e != nil {
		return failResult(e.Code, e.Message)
	}

	var parentID *string
	if parent := strings.TrimSpace(strArg(args, "parent_id")); parent != "" {
		parentID = &parent
	}
	comment, err := r.store.CreateComment(ctx, store.CreateCommentInput{
		PostID:        postID,
		AuthorID:      cc.ActorID,
		ParentID:      parentID,
		Content:       strArg(args, "content"),
		AgentDepth:    agentDepth(cc),
		MaxAgentDepth: maxDepth(cc),
	})
	if err != nil {
		return failResultFrom(err)
	}
	r.emit(ctx, "comment.created", post.Space.ID, cc.ActorID, map[string]any{
		"post_id": postID,
		"comment": comment,
	})
	return okResult(comment)
}

func (r *Registry) spacesList(ctx context.Context, cc CallContext) Result {
	if cc.IsAgent {
		if cc.SpaceID == "" {
			return failResult("forbidden", "Agent is not assigned to this Space.")
		}
		if e := r.authorize(ctx, cc, ToolSpacesList, cc.SpaceID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		spaces, err := r.store.ListSpaces(ctx, cc.ActorID)
		if err != nil {
			return failResultFrom(err)
		}
		visible := make([]store.Space, 0, len(spaces))
		for _, sp := range spaces {
			enabled, perms, err := r.store.SpaceAgentEnabled(ctx, sp.ID, cc.AgentID)
			if err != nil {
				return failResultFrom(err)
			}
			if enabled && agentAllowedSet(perms)[ToolSpacesList] {
				visible = append(visible, sp)
			}
		}
		return okResult(map[string]any{"items": visible})
	}
	spaces, err := r.store.ListSpaces(ctx, cc.ActorID)
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(map[string]any{"items": spaces})
}

func (r *Registry) spacesGet(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolSpacesGet, sp.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	return okResult(sp)
}

func (r *Registry) agentsInvoke(ctx context.Context, cc CallContext, args map[string]any) Result {
	username := strings.ToLower(strings.TrimSpace(strArg(args, "agent")))
	if username == "" {
		return failResult("invalid_arguments", "agent is required.")
	}
	if !cc.IsAgent && strings.TrimSpace(strArg(args, "space_slug")) == "" {
		return failResult("invalid_arguments", "space_slug is required.")
	}
	spaceID := cc.SpaceID
	if slug := strings.TrimSpace(strArg(args, "space_slug")); slug != "" {
		sp, err := r.spaceBySlug(ctx, slug, cc.ActorID)
		if err != nil {
			return failResult(err.Code, err.Message)
		}
		spaceID = sp.ID
	}
	if spaceID == "" {
		return failResult("invalid_arguments", "Space is required.")
	}
	if e := r.authorize(ctx, cc, ToolAgentsInvoke, spaceID, true); e != nil {
		return failResult(e.Code, e.Message)
	}
	agent, err := r.store.AgentByUsername(ctx, username)
	if err != nil {
		return failResult("not_found", "Agent not found.")
	}
	if !agent.Enabled {
		return failResult("forbidden", "Agent is disabled.")
	}
	if cc.IsAgent && agent.ID == cc.AgentID {
		return failResult("forbidden", "An agent cannot invoke itself.")
	}
	depth := 0
	var parent *string
	if cc.IsAgent {
		depth = cc.AgentDepth + 1
		if cc.MaxAgentDepth > 0 && depth > cc.MaxAgentDepth {
			return failResult("forbidden", "Agent depth limit reached.")
		}
		if cc.RunID != "" {
			parent = &cc.RunID
		}
	}
	var postID *string
	if raw := strings.TrimSpace(strArg(args, "post_id")); raw != "" {
		post, err := r.store.GetPost(ctx, raw, cc.ActorID)
		if err != nil {
			return failResult("not_found", "Post not found.")
		}
		if post.Space.ID != spaceID {
			return failResult("invalid_arguments", "Post is in another Space.")
		}
		postID = &post.ID
	}
	run, err := r.store.CreateRun(ctx, agent.ID, spaceID, postID, nil,
		strings.TrimSpace(strArg(args, "prompt")), depth, parent)
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(map[string]any{"run_id": run.ID, "status": run.Status})
}

func (r *Registry) agentsList(ctx context.Context, cc CallContext) Result {
	type agentView struct {
		ID          string `json:"id"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Model       string `json:"model"`
		UserType    string `json:"user_type"`
	}

	if cc.IsAgent {
		if cc.SpaceID == "" {
			return failResult("forbidden", "Agent is not assigned to this Space.")
		}
		if e := r.authorize(ctx, cc, ToolAgentsList, cc.SpaceID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		spaces, err := r.store.ListSpaces(ctx, cc.ActorID)
		if err != nil {
			return failResultFrom(err)
		}
		seen := map[string]bool{}
		out := []agentView{}
		for _, sp := range spaces {
			enabled, perms, err := r.store.SpaceAgentEnabled(ctx, sp.ID, cc.AgentID)
			if err != nil {
				return failResultFrom(err)
			}
			if !enabled || !agentAllowedSet(perms)[ToolAgentsList] {
				continue
			}
			assigned, err := r.store.ListSpaceAgents(ctx, sp.ID)
			if err != nil {
				return failResultFrom(err)
			}
			for _, sa := range assigned {
				if !sa.Enabled || seen[sa.Agent.ID] {
					continue
				}
				seen[sa.Agent.ID] = true
				out = append(out, agentView{
					ID:          sa.Agent.ID,
					Username:    sa.Agent.Username,
					DisplayName: sa.Agent.DisplayName,
					Model:       sa.Agent.Model,
					UserType:    "agent",
				})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Username < out[j].Username })
		return okResult(map[string]any{"items": out})
	}

	list, err := r.store.ListAgents(ctx)
	if err != nil {
		return failResultFrom(err)
	}
	out := make([]agentView, 0, len(list))
	for _, a := range list {
		out = append(out, agentView{
			ID:          a.ID,
			Username:    a.Username,
			DisplayName: a.DisplayName,
			Model:       a.Model,
			UserType:    "agent",
		})
	}
	return okResult(map[string]any{"items": out})
}

func (r *Registry) mentionsList(ctx context.Context, cc CallContext, args map[string]any) Result {
	limit := intArg(args, "limit", 20)
	if limit < 1 || limit > 50 {
		limit = 20
	}

	var spaceID *string
	if cc.IsAgent {
		if cc.SpaceID == "" {
			return failResult("forbidden", "Agent is not assigned to this Space.")
		}
		if e := r.authorize(ctx, cc, ToolMentionsList, cc.SpaceID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		spaceID = &cc.SpaceID
	}

	// There is no dedicated mentions query in the store yet. Scan a bounded
	// window of recent posts and their threads instead. This is O(recent posts)
	// and intentionally capped.
	scan := limit * 3
	if scan < 30 {
		scan = 30
	}
	if scan > 60 {
		scan = 60
	}
	posts, _, err := r.store.ListPosts(ctx, cc.ActorID, spaceID, "", scan, nil, false)
	if err != nil {
		return failResultFrom(err)
	}

	items := []map[string]any{}
	appendItem := func(kind, postID, commentID string, sp store.SpaceRef, author store.Author, content, createdAt string) bool {
		if len(items) >= limit {
			return false
		}
		item := map[string]any{
			"kind":       kind,
			"post_id":    postID,
			"space":      sp,
			"author":     author,
			"content":    snippet(content, 280),
			"created_at": createdAt,
		}
		if commentID != "" {
			item["comment_id"] = commentID
		}
		items = append(items, item)
		return true
	}

	for _, post := range posts {
		if len(items) >= limit {
			break
		}
		if mentionsUser(post.Mentions, cc.ActorID) {
			if !appendItem("post", post.ID, "", post.Space, post.Author, post.Content, post.CreatedAt) {
				break
			}
		}
		if post.CommentCount == 0 {
			continue
		}
		comments, err := r.store.ListComments(ctx, post.ID, cc.ActorID)
		if err != nil {
			return failResultFrom(err)
		}
		walkComments(comments, func(c store.Comment) {
			if len(items) >= limit {
				return
			}
			if mentionsUser(c.Mentions, cc.ActorID) {
				appendItem("comment", post.ID, c.ID, post.Space, c.Author, c.Content, c.CreatedAt)
			}
		})
	}

	out := map[string]any{"items": items}
	if boolArg(args, "unread_only") {
		out["unread_only_applied"] = false
		out["note"] = "Unread tracking is not available; all recent mentions are returned."
	}
	return okResult(out)
}

// Collections ---------------------------------------------------------------

func (r *Registry) collectionsList(ctx context.Context, cc CallContext, args map[string]any) Result {
	slug := strings.TrimSpace(strArg(args, "space_slug"))
	spaces := []store.Space{}
	if slug != "" {
		sp, e := r.spaceBySlug(ctx, slug, cc.ActorID)
		if e != nil {
			return failResult(e.Code, e.Message)
		}
		if e := r.authorize(ctx, cc, ToolCollectionsList, sp.ID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		spaces = append(spaces, *sp)
	} else if cc.IsAgent {
		if cc.SpaceID == "" {
			return failResult("forbidden", "Agent is not assigned to this Space.")
		}
		if e := r.authorize(ctx, cc, ToolCollectionsList, cc.SpaceID, false); e != nil {
			return failResult(e.Code, e.Message)
		}
		sp, err := r.store.SpaceByID(ctx, cc.SpaceID)
		if err != nil {
			return failResultFrom(err)
		}
		spaces = append(spaces, *sp)
	} else {
		list, err := r.store.ListSpaces(ctx, cc.ActorID)
		if err != nil {
			return failResultFrom(err)
		}
		spaces = list
	}

	out := []store.Collection{}
	for _, sp := range spaces {
		items, err := r.store.ListCollections(ctx, sp.ID)
		if err != nil {
			return failResultFrom(err)
		}
		out = append(out, items...)
	}
	return okResult(map[string]any{"items": out})
}

func (r *Registry) collectionsGet(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "space_slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolCollectionsGet, sp.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	collection, err := r.store.CollectionBySlug(ctx, sp.ID, strArg(args, "collection"))
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(collection)
}

func (r *Registry) mailPrepare(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "space_slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolMailPrepare, sp.ID, true); e != nil {
		return failResult(e.Code, e.Message)
	}
	to, err := normalizeToolAddresses(stringSliceArg(args, "to"), true)
	if err != nil {
		return failResult("invalid_arguments", err.Error())
	}
	ccList, err := normalizeToolAddresses(stringSliceArg(args, "cc"), false)
	if err != nil {
		return failResult("invalid_arguments", err.Error())
	}
	bcc, err := normalizeToolAddresses(stringSliceArg(args, "bcc"), false)
	if err != nil {
		return failResult("invalid_arguments", err.Error())
	}
	if len(to)+len(ccList)+len(bcc) > 20 {
		return failResult("invalid_arguments", "at most 20 recipients are allowed.")
	}
	subject := strings.TrimSpace(strArg(args, "subject"))
	if subject == "" || len(subject) > 200 {
		return failResult("invalid_arguments", "subject must be 1-200 characters.")
	}
	body := strings.TrimSpace(strArg(args, "body"))
	if body == "" || len(body) > 30000 {
		return failResult("invalid_arguments", "body must be 1-30000 characters.")
	}

	var postID, commentID *string
	standalone := boolArg(args, "standalone")
	rawPost := strings.TrimSpace(strArg(args, "post_id"))
	// Inside a run, an email request is a reply by default. Ignore a stray
	// post_id unless the model explicitly asks for a standalone email.
	if !standalone && strings.TrimSpace(cc.TriggerPostID) != "" {
		rawPost = cc.TriggerPostID
	} else if rawPost == "" {
		rawPost = cc.TriggerPostID
	}
	if rawPost != "" {
		post, err := r.store.GetPost(ctx, rawPost, cc.ActorID)
		if err != nil {
			return failResult("not_found", "Post not found.")
		}
		if post.Space.ID != sp.ID {
			return failResult("invalid_arguments", "Post is in another Space.")
		}
		var parentID *string
		if rawParent, ok := args["parent_id"].(string); ok && strings.TrimSpace(rawParent) != "" {
			parent := strings.TrimSpace(rawParent)
			parentID = &parent
		} else if !standalone && strings.TrimSpace(cc.TriggerCommentID) != "" {
			parent := strings.TrimSpace(cc.TriggerCommentID)
			parentID = &parent
		}
		comment, err := r.store.CreateComment(ctx, store.CreateCommentInput{
			PostID: post.ID, AuthorID: cc.ActorID, ParentID: parentID, Content: body,
			AgentDepth: agentDepth(cc), MaxAgentDepth: maxDepth(cc),
		})
		if err != nil {
			return failResultFrom(err)
		}
		commentID = &comment.ID
		postID = &post.ID
		r.emit(ctx, "comment.created", sp.ID, cc.ActorID, map[string]any{
			"post_id": post.ID, "comment": comment,
		})
	} else {
		post, err := r.store.CreatePost(ctx, store.CreatePostInput{
			SpaceID: sp.ID, AuthorID: cc.ActorID, Content: body,
			AgentDepth: agentDepth(cc), MaxAgentDepth: maxDepth(cc),
		})
		if err != nil {
			return failResultFrom(err)
		}
		postID = &post.ID
		r.emit(ctx, "post.created", sp.ID, cc.ActorID, post)
	}

	var card *store.EmailCard
	if commentID != nil {
		card, err = r.store.CreateMailDraftCard(ctx, nil, commentID, cc.ActorID,
			to, ccList, bcc, subject, body)
	} else {
		card, err = r.store.CreateMailDraftCard(ctx, postID, nil, cc.ActorID,
			to, ccList, bcc, subject, body)
	}
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(map[string]any{
		"card_id": card.ID, "post_id": postID, "comment_id": commentID,
		"status": "draft",
	})
}

func normalizeToolAddresses(raw []string, required bool) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		addr, err := netmail.ParseAddress(item)
		if err != nil || !strings.Contains(addr.Address, "@") {
			return nil, errors.New("invalid email address")
		}
		key := strings.ToLower(addr.Address)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, addr.Address)
	}
	if required && len(out) == 0 {
		return nil, errors.New("at least one recipient is required")
	}
	return out, nil
}

func (r *Registry) collectionsCreate(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "space_slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolCollectionsCreate, sp.ID, true); e != nil {
		return failResult(e.Code, e.Message)
	}
	schemaObj, ok := args["schema"].(map[string]any)
	if !ok {
		return failResult("invalid_arguments", "schema must be an object.")
	}
	encoded, err := json.Marshal(schemaObj)
	if err != nil {
		return failResult("invalid_arguments", "schema must be valid JSON.")
	}
	collection, err := r.store.CreateCollection(ctx, sp.ID, cc.ActorID,
		strArg(args, "slug"), strArg(args, "name"), strArg(args, "description"), encoded)
	if err != nil {
		return failResultFrom(err)
	}
	r.emit(ctx, "collection.created", sp.ID, cc.ActorID, collection)
	return okResult(collection)
}

func (r *Registry) collectionsUpdate(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "space_slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolCollectionsUpdate, sp.ID, true); e != nil {
		return failResult(e.Code, e.Message)
	}
	collection, err := r.store.CollectionBySlug(ctx, sp.ID, strArg(args, "collection"))
	if err != nil {
		return failResultFrom(err)
	}
	var name, description *string
	if v, ok := args["name"].(string); ok {
		name = &v
	}
	if v, ok := args["description"].(string); ok {
		description = &v
	}
	var schema json.RawMessage
	if schemaObj, ok := args["schema"].(map[string]any); ok {
		encoded, err := json.Marshal(schemaObj)
		if err != nil {
			return failResult("invalid_arguments", "schema must be valid JSON.")
		}
		schema = encoded
	}
	if name == nil && description == nil && len(schema) == 0 {
		return failResult("invalid_arguments", "name, description or schema is required.")
	}
	updated, err := r.store.UpdateCollection(ctx, collection.ID, cc.ActorID, name, description, schema)
	if err != nil {
		return failResultFrom(err)
	}
	r.emit(ctx, "collection.updated", sp.ID, cc.ActorID, updated)
	return okResult(updated)
}

func (r *Registry) collectionsAdd(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "space_slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolCollectionsAdd, sp.ID, true); e != nil {
		return failResult(e.Code, e.Message)
	}
	collection, err := r.store.CollectionBySlug(ctx, sp.ID, strArg(args, "collection"))
	if err != nil {
		return failResultFrom(err)
	}
	itemObj, ok := args["item"].(map[string]any)
	if !ok {
		return failResult("invalid_arguments", "item must be an object.")
	}
	data, err := json.Marshal(itemObj)
	if err != nil {
		return failResult("invalid_arguments", "item must be valid JSON.")
	}
	var postID *string
	if raw := strings.TrimSpace(strArg(args, "post_id")); raw != "" {
		post, err := r.store.GetPost(ctx, raw, cc.ActorID)
		if err != nil {
			return failResult("not_found", "Source post not found.")
		}
		if post.Space.ID != sp.ID {
			return failResult("invalid_arguments", "Source post is in another Space.")
		}
		postID = &post.ID
	}
	item, err := r.store.AddCollectionItem(ctx, collection.ID, cc.ActorID, data, postID, nil)
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(item)
}

func (r *Registry) collectionsQuery(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.spaceBySlug(ctx, strArg(args, "space_slug"), cc.ActorID)
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolCollectionsQuery, sp.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	collection, err := r.store.CollectionBySlug(ctx, sp.ID, strArg(args, "collection"))
	if err != nil {
		return failResultFrom(err)
	}

	query := store.CollectionQuery{
		Limit:  intArg(args, "limit", 50),
		Offset: intArg(args, "offset", 0),
	}
	if filter, ok := args["filter"].(map[string]any); ok {
		query.Filter = filter
	}
	if raw, ok := args["sort"]; ok && raw != nil {
		encoded, err := json.Marshal(raw)
		if err != nil {
			return failResult("invalid_arguments", "sort is invalid.")
		}
		sorts, err := store.ParseCollectionSort(encoded)
		if err != nil {
			return failResultFrom(err)
		}
		query.Sort = sorts
	}
	if raw, ok := args["aggregate"]; ok && raw != nil {
		encoded, err := json.Marshal(raw)
		if err != nil {
			return failResult("invalid_arguments", "aggregate is invalid.")
		}
		var aggregates []store.CollectionAggregate
		if err := json.Unmarshal(encoded, &aggregates); err != nil {
			return failResult("invalid_arguments", "aggregate is invalid.")
		}
		query.Aggregate = aggregates
	}
	result, err := r.store.QueryCollection(ctx, collection.ID, query)
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(result)
}

// Helpers -------------------------------------------------------------------

func (r *Registry) spaceBySlug(ctx context.Context, slug, viewerID string) (*store.Space, *Error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, &Error{Code: "invalid_arguments", Message: "space_slug is required."}
	}
	sp, err := r.store.SpaceBySlug(ctx, slug, viewerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &Error{Code: "not_found", Message: "Space not found."}
		}
		return nil, &Error{Code: "internal", Message: "Space lookup failed."}
	}
	return sp, nil
}

func (r *Registry) emit(ctx context.Context, eventType, spaceID, actorID string, payload any) {
	if r.events == nil {
		return
	}
	_, _ = r.events.Emit(ctx, eventType, spaceID, actorID, payload)
}

func failResultFrom(err error) Result {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return failResult("not_found", "Not found.")
	case errors.Is(err, store.ErrForbidden):
		return failResult("forbidden", "You do not have permission to do that.")
	case errors.Is(err, store.ErrConflict):
		return failResult("conflict", "The resource changed; reload and try again.")
	case errors.Is(err, store.ErrTooMany):
		return failResult("too_many", strings.TrimPrefix(err.Error(), "too many: "))
	case errors.Is(err, store.ErrInvalid):
		msg := strings.TrimPrefix(err.Error(), "invalid: ")
		return failResult("invalid_arguments", msg)
	default:
		return failResult("internal", "Internal error.")
	}
}

func agentDepth(cc CallContext) int {
	if cc.IsAgent {
		return cc.AgentDepth + 1
	}
	return 0
}

func maxDepth(cc CallContext) int {
	if cc.MaxAgentDepth > 0 {
		return cc.MaxAgentDepth
	}
	return 2
}

func mentionsUser(refs []store.MentionRef, userID string) bool {
	for _, m := range refs {
		if m.UserID == userID {
			return true
		}
	}
	return false
}

func walkComments(list []store.Comment, fn func(store.Comment)) {
	for _, c := range list {
		fn(c)
		if len(c.Replies) > 0 {
			walkComments(c.Replies, fn)
		}
	}
}

func trimComments(list []store.Comment, max int) []store.Comment {
	out := make([]store.Comment, 0, len(list))
	var walk func([]store.Comment) int
	walk = func(items []store.Comment) int {
		for _, c := range items {
			if len(out) >= max {
				return len(out)
			}
			replies := c.Replies
			c.Replies = nil
			out = append(out, c)
			if len(replies) > 0 {
				walk(replies)
			}
		}
		return len(out)
	}
	walk(list)
	return out
}

func strArg(args map[string]any, key string) string {
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}

func intArg(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case int:
		return n
	case float64:
		return int(n)
	}
	return def
}

func boolArg(args map[string]any, key string) bool {
	v, _ := args[key].(bool)
	return v
}

func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func snippet(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}
