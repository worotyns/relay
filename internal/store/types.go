package store

import "encoding/json"

// User is an instance account. Agents are users too.
type User struct {
	ID              string  `json:"id"`
	Email           string  `json:"-"`
	Username        string  `json:"username"`
	DisplayName     string  `json:"display_name"`
	AvatarPath      *string `json:"-"`
	UserType        string  `json:"user_type"`
	Status          string  `json:"status"`
	IsInstanceAdmin bool    `json:"is_instance_admin"`
	IsEmailGuest    bool    `json:"is_email_guest,omitempty"`
	CreatedAt       string  `json:"created_at"`
}

// PublicUser is safe to return for any authenticated viewer.
type PublicUser struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	UserType    string  `json:"user_type"`
	AvatarURL   *string `json:"avatar_url"`
	CreatedAt   string  `json:"created_at"`
}

// Author is the compact identity embedded in posts and comments.
type Author struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	UserType    string `json:"user_type"`
	// Email is populated only for email guests; never for regular users.
	Email     string  `json:"email,omitempty"`
	AvatarURL *string `json:"avatar_url"`
}

// Space is a namespace within the instance.
type Space struct {
	ID             string   `json:"id"`
	Slug           string   `json:"slug"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	CreatedBy      string   `json:"-"`
	CreatedAt      string   `json:"created_at"`
	ArchivedAt     *string  `json:"archived_at"`
	Role           string   `json:"role,omitempty"`
	MemberCount    int      `json:"member_count"`
	ReactionEmojis []string `json:"reaction_emojis"`
}

// SpaceRef is the compact Space identity embedded in posts.
type SpaceRef struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Tag is a post tag scoped to a Space.
type Tag struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Attachment is a media row. URL is built by the server.
type Attachment struct {
	ID          string          `json:"id"`
	UploadedBy  string          `json:"-"`
	Filename    string          `json:"filename"`
	MimeType    string          `json:"mime_type"`
	SizeBytes   int64           `json:"size_bytes"`
	Encrypted   bool            `json:"encrypted"`
	URL         string          `json:"url,omitempty"`
	StorageKey  string          `json:"-"`
	PostID      *string         `json:"-"`
	CommentID   *string         `json:"-"`
	VaultNoteID *string         `json:"-"`
	ArtifactID  *string         `json:"-"`
	Metadata    json.RawMessage `json:"metadata,omitempty"`
	CreatedAt   string          `json:"created_at"`
}

// ArtifactRef is the compact identity embedded in posts and comments.
type ArtifactRef struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	SpaceSlug string `json:"space_slug"`
}

// CollectionRef is the compact identity embedded in posts and comments.
type CollectionRef struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	SpaceSlug string `json:"space_slug"`
	ItemCount int    `json:"item_count"`
}

// Artifact is a durable Markdown document. Content is populated by detail reads
// and omitted from list responses.
type Artifact struct {
	ID              string       `json:"id"`
	Space           SpaceRef     `json:"space"`
	Slug            string       `json:"slug"`
	Title           string       `json:"title"`
	Description     string       `json:"description"`
	CurrentRevision int          `json:"current_revision"`
	ContentMD       string       `json:"content_md,omitempty"`
	Attachments     []Attachment `json:"attachments"`
	CreatedBy       Author       `json:"created_by"`
	CreatedAt       string       `json:"created_at"`
	UpdatedAt       string       `json:"updated_at"`
	ArchivedAt      *string      `json:"archived_at,omitempty"`
	DeletedAt       *string      `json:"deleted_at,omitempty"`
}

// ArtifactRevision is one append-only version of an artifact.
type ArtifactRevision struct {
	ID         string `json:"id"`
	ArtifactID string `json:"artifact_id"`
	Revision   int    `json:"revision"`
	ContentMD  string `json:"content_md"`
	CreatedBy  Author `json:"created_by"`
	CreatedAt  string `json:"created_at"`
}

// Backlink is one post, comment or artifact that references an artifact.
type Backlink struct {
	SourceType string `json:"source_type"`
	SourceID   string `json:"source_id"`
	Title      string `json:"title"`
	Slug       string `json:"slug,omitempty"`
	Snippet    string `json:"snippet"`
	SpaceSlug  string `json:"space_slug"`
	PostID     string `json:"post_id,omitempty"`
	Author     Author `json:"author"`
	CreatedAt  string `json:"created_at"`
}

// Reaction is an aggregated emoji reaction.
type Reaction struct {
	ID      string `json:"reaction_id,omitempty"`
	Emoji   string `json:"emoji"`
	Count   int    `json:"count"`
	Reacted bool   `json:"reacted"`
}

// MentionRef is a resolved mention on a post or comment.
type MentionRef struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
}

// AgentRunRef is the compact run status shown on agent content.
type AgentRunRef struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"`
	CostUSD      float64 `json:"cost_usd"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	DurationMS   int64   `json:"duration_ms,omitempty"`
	ErrorMessage *string `json:"error_message,omitempty"`
}

// Post is the timeline record.
type Post struct {
	ID            string          `json:"id"`
	Space         SpaceRef        `json:"space"`
	Author        Author          `json:"author"`
	Content       string          `json:"content"`
	Tags          []Tag           `json:"tags"`
	Attachments   []Attachment    `json:"attachments"`
	Secrets       []PostSecret    `json:"secrets"`
	Reactions     []Reaction      `json:"reactions"`
	CommentCount  int             `json:"comment_count"`
	Mentions      []MentionRef    `json:"mentions"`
	Artifacts     []ArtifactRef   `json:"artifacts"`
	Collections   []CollectionRef `json:"collections"`
	AgentRun      *AgentRunRef    `json:"agent_run,omitempty"`
	EmailCard     *EmailCard      `json:"email_card,omitempty"`
	ReplyToPostID *string         `json:"reply_to_post_id,omitempty"`
	PinnedAt      *string         `json:"pinned_at,omitempty"`
	PinnedBy      *string         `json:"pinned_by,omitempty"`
	ArchivedAt    *string         `json:"archived_at,omitempty"`
	ArchivedBy    *string         `json:"archived_by,omitempty"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
	DeletedAt     *string         `json:"deleted_at"`
	_raw          json.RawMessage `json:"-"`
}

// Comment belongs to a post; ParentID points at the comment being answered.
type Comment struct {
	ID          string          `json:"id"`
	PostID      string          `json:"post_id"`
	ParentID    *string         `json:"parent_id"`
	Author      Author          `json:"author"`
	Content     string          `json:"content"`
	Attachments []Attachment    `json:"attachments"`
	Reactions   []Reaction      `json:"reactions"`
	Mentions    []MentionRef    `json:"mentions"`
	Artifacts   []ArtifactRef   `json:"artifacts"`
	Collections []CollectionRef `json:"collections"`
	EmailCard   *EmailCard      `json:"email_card,omitempty"`
	Replies     []Comment       `json:"replies,omitempty"`
	ArchivedAt  *string         `json:"archived_at,omitempty"`
	ArchivedBy  *string         `json:"archived_by,omitempty"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	DeletedAt   *string         `json:"deleted_at"`
}

// Thread is a post with its comments.
type Thread struct {
	Post     Post      `json:"post"`
	Comments []Comment `json:"comments"`
	Watching bool      `json:"watching"`
}

// Agent is an agent definition linked to a user account.
type Agent struct {
	ID              string          `json:"id"`
	UserID          string          `json:"user_id"`
	Username        string          `json:"username"`
	DisplayName     string          `json:"display_name"`
	AvatarURL       *string         `json:"avatar_url"`
	Provider        string          `json:"provider"`
	Model           string          `json:"model"`
	SystemPrompt    string          `json:"system_prompt,omitempty"`
	Config          json.RawMessage `json:"config"`
	ToolPermissions json.RawMessage `json:"tool_permissions"`
	MCPServers      []string        `json:"mcp_servers"`
	Enabled         bool            `json:"enabled"`
	CreatedAt       string          `json:"created_at"`
}

// AgentRun is a durable execution record.
type AgentRun struct {
	ID             string  `json:"id"`
	AgentID        string  `json:"agent_id"`
	AgentUsername  string  `json:"agent_username,omitempty"`
	SpaceID        string  `json:"space_id"`
	TriggerPostID  *string `json:"trigger_post_id,omitempty"`
	TriggerComment *string `json:"trigger_comment_id,omitempty"`
	ResultPostID   *string `json:"result_post_id,omitempty"`
	ResultComment  *string `json:"result_comment_id,omitempty"`
	Status         string  `json:"status"`
	Model          string  `json:"model"`
	Prompt         string  `json:"prompt,omitempty"`
	InputTokens    int     `json:"input_tokens"`
	OutputTokens   int     `json:"output_tokens"`
	CostUSD        float64 `json:"cost_usd"`
	Depth          int     `json:"depth"`
	ParentRunID    *string `json:"parent_run_id,omitempty"`
	ErrorMessage   *string `json:"error_message,omitempty"`
	StartedAt      *string `json:"started_at,omitempty"`
	FinishedAt     *string `json:"finished_at,omitempty"`
	CreatedAt      string  `json:"created_at"`
}

// AgentRunEvent is one step in a run.
type AgentRunEvent struct {
	ID        string          `json:"id"`
	RunID     string          `json:"run_id"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt string          `json:"created_at"`
}

// VaultNote is ciphertext plus non-sensitive metadata.
type VaultNote struct {
	ID               string          `json:"id"`
	Space            SpaceRef        `json:"space"`
	CurrentRevision  int             `json:"current_revision"`
	EncryptedPayload string          `json:"encrypted_payload,omitempty"`
	Recipients       []string        `json:"recipients"`
	Metadata         json.RawMessage `json:"metadata"`
	CreatedBy        Author          `json:"created_by"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
	DeletedAt        *string         `json:"deleted_at"`
}

// PublicKey is a registered OpenPGP public key.
type PublicKey struct {
	ID          string  `json:"id"`
	UserID      string  `json:"user_id"`
	Username    string  `json:"username"`
	Fingerprint string  `json:"fingerprint"`
	Armored     string  `json:"public_key_armored,omitempty"`
	Label       string  `json:"label"`
	CreatedAt   string  `json:"created_at"`
	RevokedAt   *string `json:"revoked_at"`
}

// Job is a durable queue item.
type Job struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Payload     string `json:"payload_json"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	MaxAttempts int    `json:"max_attempts"`
	AvailableAt string `json:"available_at"`
	LockedUntil *string
	LockedBy    *string
	LastError   *string
	CreatedAt   string
	FinishedAt  *string
}

// JobStats summarizes queue health.
type JobStats struct {
	Queued  int `json:"queued"`
	Running int `json:"running"`
	Dead    int `json:"dead"`
	Oldest  int `json:"oldest_queued_seconds"`
}

// API token record.
type APIToken struct {
	ID         string   `json:"id"`
	UserID     string   `json:"user_id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"token_prefix"`
	Scopes     []string `json:"scopes"`
	ExpiresAt  *string  `json:"expires_at"`
	LastUsedAt *string  `json:"last_used_at"`
	CreatedAt  string   `json:"created_at"`
	RevokedAt  *string  `json:"revoked_at"`
}

// Session record (without the raw token).
type Session struct {
	ID         string
	UserID     string
	ExpiresAt  string
	CreatedAt  string
	LastSeenAt string
}

// MentionItem is a resolved mention for an agent or user inbox.
type MentionItem struct {
	ID          string  `json:"id"`
	PostID      string  `json:"post_id"`
	CommentID   *string `json:"comment_id,omitempty"`
	SpaceID     string  `json:"space_id"`
	SpaceSlug   string  `json:"space_slug"`
	Actor       Author  `json:"actor"`
	PostContent string  `json:"post_content"`
	CommentText string  `json:"comment_text,omitempty"`
	CreatedAt   string  `json:"created_at"`
}

// Collection is a schema-backed dataset owned by a Space.
type Collection struct {
	ID                   string          `json:"id"`
	SpaceID              string          `json:"space_id"`
	SpaceSlug            string          `json:"space_slug"`
	Slug                 string          `json:"slug"`
	Name                 string          `json:"name"`
	Description          string          `json:"description"`
	Schema               json.RawMessage `json:"schema"`
	CurrentSchemaVersion int             `json:"current_schema_version"`
	CreatedBy            Author          `json:"created_by"`
	ItemCount            int             `json:"item_count"`
	CreatedAt            string          `json:"created_at"`
	UpdatedAt            string          `json:"updated_at"`
	ArchivedAt           *string         `json:"archived_at"`
}

// CollectionItem is one validated row in a collection. Item is the stored JSON
// object; SchemaVersion is the schema it was validated against.
type CollectionItem struct {
	ID              string          `json:"id"`
	CollectionID    string          `json:"collection_id"`
	SchemaVersion   int             `json:"schema_version"`
	Item            json.RawMessage `json:"item"`
	CreatedBy       Author          `json:"created_by"`
	SourcePostID    *string         `json:"source_post_id"`
	SourceCommentID *string         `json:"source_comment_id"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
	DeletedAt       *string         `json:"deleted_at"`
	SpaceID         string          `json:"-"`
	SpaceSlug       string          `json:"-"`
}

// CollectionSort is one safe ORDER BY clause.
type CollectionSort struct {
	Field string `json:"field"`
	Dir   string `json:"dir"`
}

// CollectionAggregate asks for one count/sum/avg/min/max/group_by result.
type CollectionAggregate struct {
	Op    string `json:"op"`
	Field string `json:"field,omitempty"`
}

// CollectionQuery is the safe, whitelisted query contract.
type CollectionQuery struct {
	Filter    map[string]any        `json:"filter,omitempty"`
	Sort      []CollectionSort      `json:"sort,omitempty"`
	Limit     int                   `json:"limit,omitempty"`
	Offset    int                   `json:"offset,omitempty"`
	Aggregate []CollectionAggregate `json:"aggregate,omitempty"`
}

// CollectionGroup is one group_by bucket.
type CollectionGroup struct {
	Value any `json:"value"`
	Count int `json:"count"`
}

// CollectionAggregateResult is one aggregate value.
type CollectionAggregateResult struct {
	Op     string            `json:"op"`
	Field  string            `json:"field,omitempty"`
	Value  any               `json:"value,omitempty"`
	Groups []CollectionGroup `json:"groups,omitempty"`
}

// CollectionQueryResult is the full query response.
type CollectionQueryResult struct {
	Items      []CollectionItem            `json:"items"`
	Aggregates []CollectionAggregateResult `json:"aggregates"`
	Total      int                         `json:"total"`
}

// PostSecret is client-side encrypted content attached to a post. EncryptedPayload
// is only populated by GetPostSecret; list responses expose metadata only.
type PostSecret struct {
	ID               string   `json:"id"`
	PostID           string   `json:"post_id"`
	CreatedBy        Author   `json:"created_by"`
	Recipients       []string `json:"recipients"`
	RecipientCount   int      `json:"recipient_count"`
	EncryptedPayload string   `json:"encrypted_payload,omitempty"`
	CreatedAt        string   `json:"created_at"`
}

// EmailCard is the metadata for an email sent from Relay. To/Cc are safe to show
// to the Space; Bcc is only counted, never exposed.
type EmailCard struct {
	ID        string   `json:"id"`
	PostID    *string  `json:"post_id,omitempty"`
	CommentID *string  `json:"comment_id,omitempty"`
	CreatedBy Author   `json:"created_by"`
	To        []string `json:"to"`
	Cc        []string `json:"cc"`
	BccCount  int      `json:"bcc_count"`
	Subject   string   `json:"subject"`
	BodyMD    string   `json:"body_md"`
	Status    string   `json:"status"`
	Draft     bool     `json:"draft,omitempty"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}
