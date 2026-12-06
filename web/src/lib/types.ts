export type UserType = 'human' | 'agent' | 'guest'

export interface User {
  id: string
  username: string
  display_name: string
  user_type: UserType
  is_instance_admin: boolean
  created_at: string
}

export interface PublicUser {
  id: string
  username: string
  display_name: string
  /** Present only for email guests. */
  email?: string
  user_type: UserType
  avatar_url: string | null
  created_at: string
}

export interface Author {
  id: string
  username: string
  display_name: string
  /** Present only for email guests. */
  email?: string
  user_type: UserType
  avatar_url: string | null
}

export interface Space {
  id: string
  slug: string
  name: string
  description: string
  created_at: string
  archived_at: string | null
  role?: '' | 'admin' | 'member' | 'readonly'
  member_count: number
  reaction_emojis?: string[]
}

export interface SpaceRef {
  id: string
  slug: string
  name: string
}

export interface Tag {
  slug: string
  name: string
}

export interface Attachment {
  id: string
  filename: string
  mime_type: string
  size_bytes: number
  encrypted?: boolean
  url?: string
  metadata?: unknown
  created_at?: string
}

export interface Reaction {
  emoji: string
  count: number
  reacted: boolean
  reaction_id?: string
}

export interface MentionRef {
  user_id: string
  username: string
}

export interface ArtifactRef {
  id: string
  slug: string
  title: string
  space_slug: string
}

export interface Artifact {
  id: string
  space: SpaceRef
  slug: string
  title: string
  description: string
  current_revision: number
  content_md?: string
  attachments: Attachment[]
  created_by: Author
  created_at: string
  updated_at: string
  archived_at?: string | null
  deleted_at?: string | null
}

export interface ArtifactRevision {
  id: string
  artifact_id: string
  revision: number
  content_md: string
  created_by: Author
  created_at: string
}

export interface ArtifactBacklink {
  source_type: 'post' | 'comment' | 'artifact'
  source_id: string
  title: string
  slug?: string
  snippet: string
  space_slug: string
  post_id?: string
  author: Author
  created_at: string
}

export interface AgentRunRef {
  id: string
  status: AgentRunStatus
  cost_usd: number
  input_tokens: number
  output_tokens: number
  duration_ms?: number
  error_message?: string
}

export type AgentRunStatus = 'queued' | 'running' | 'completed' | 'failed' | 'cancelled'

export interface Post {
  id: string
  space: SpaceRef
  author: Author
  content: string
  tags: Tag[]
  attachments: Attachment[]
  secrets?: PostSecret[]
  reactions: Reaction[]
  comment_count: number
  mentions: MentionRef[]
  artifacts: ArtifactRef[]
  collections?: CollectionRef[]
  agent_run?: AgentRunRef | null
  email_card?: EmailCard | null
  reply_to_post_id?: string
  created_at: string
  updated_at: string
  deleted_at: string | null
  pinned_at?: string | null
  pinned_by?: string | null
  archived_at?: string | null
  archived_by?: string | null
  /** Local-only marker for an optimistic post waiting in the outbox. */
  _queued?: boolean
  _outboxId?: string
  _error?: string
}

export interface CollectionRef {
  id: string
  slug: string
  name: string
  space_slug: string
  item_count: number
}

export interface Comment {
  id: string
  post_id: string
  parent_id: string | null
  author: Author
  content: string
  attachments: Attachment[]
  secrets?: PostSecret[]
  reactions: Reaction[]
  mentions: MentionRef[]
  artifacts: ArtifactRef[]
  collections?: CollectionRef[]
  replies?: Comment[]
  email_card?: EmailCard | null
  archived_at?: string | null
  archived_by?: string | null
  created_at: string
  updated_at: string
  deleted_at: string | null
}

export interface Thread {
  post: Post
  comments: Comment[]
  watching: boolean
}

export interface Page<T> {
  items: T[]
  next_cursor: string | null
}

export interface Agent {
  id: string
  user_id: string
  username: string
  display_name: string
  avatar_url: string | null
  provider: string
  model: string
  system_prompt?: string
  config: unknown
  tool_permissions?: { allow?: string[] } | null
  mcp_servers?: string[]
  enabled: boolean
  created_at: string
}

export interface AgentRun {
  id: string
  agent_id: string
  agent_username?: string
  space_id: string
  trigger_post_id?: string
  trigger_comment_id?: string
  result_post_id?: string
  result_comment_id?: string
  status: AgentRunStatus
  model: string
  prompt?: string
  input_tokens: number
  output_tokens: number
  cost_usd: number
  depth: number
  parent_run_id?: string
  error_message?: string
  started_at?: string
  finished_at?: string
  created_at: string
}

export interface AgentRunEvent {
  id: string
  run_id: string
  type: string
  payload: unknown
  created_at: string
}

export interface Member {
  user: PublicUser
  role: 'admin' | 'member' | 'readonly'
  created_at: string
}

export interface SpaceAgent {
  agent: Agent
  enabled: boolean
  tool_permissions: string
}

export type JsonSchema = Record<string, unknown>

export interface Collection {
  id: string
  space_id: string
  space_slug: string
  slug: string
  name: string
  description: string
  schema: JsonSchema
  current_schema_version: number
  created_by: Author
  item_count: number
  created_at: string
  updated_at: string
  archived_at: string | null
}

export interface CollectionItem {
  id: string
  collection_id: string
  schema_version: number
  item: Record<string, unknown>
  created_by: Author
  source_post_id: string | null
  source_comment_id: string | null
  created_at: string
  updated_at: string
  deleted_at: string | null
}

export interface CollectionSort {
  field: string
  dir: 'asc' | 'desc'
}

export interface CollectionAggregate {
  op: 'count' | 'sum' | 'avg' | 'min' | 'max' | 'group_by'
  field?: string
}

export interface CollectionGroup {
  value: unknown
  count: number
}

export interface CollectionAggregateResult {
  op: string
  field?: string
  value?: unknown
  groups?: CollectionGroup[]
}

export interface CollectionQueryRequest {
  filter?: Record<string, unknown>
  sort?: CollectionSort[]
  limit?: number
  offset?: number
  aggregate?: CollectionAggregate[]
}

export interface CollectionQueryResult {
  items: CollectionItem[]
  aggregates: CollectionAggregateResult[]
  total: number
}

export interface CollectionItemsPage {
  items: CollectionItem[]
  total: number
  limit: number
  offset: number
}

export interface PublicKey {
  id: string
  user_id: string
  username: string
  fingerprint: string
  public_key_armored?: string
  label: string
  created_at: string
  revoked_at: string | null
}

export interface VaultNote {
  id: string
  space: SpaceRef
  current_revision: number
  encrypted_payload: string
  recipients: string[]
  metadata: unknown
  created_by: Author
  created_at: string
  updated_at: string
  deleted_at: string | null
}

export interface VaultAuditEvent {
  id: string
  space_id: string
  note_id?: string
  actor_id: string
  event_type: string
  metadata: unknown
  created_at: string
}

export interface VaultNoteDetail {
  note: VaultNote
  attachments: Attachment[]
}

export interface NotificationPrefs {
  mentions: boolean
  replies: boolean
  agent_responses: boolean
  email?: boolean
  watch?: boolean
  muted_spaces?: string[]
}

export interface MeResponse {
  user: User
  spaces: Space[]
  csrf_token: string
  dev_mode?: boolean
  version?: string
  vapid_public_key?: string
  vault_enabled?: boolean
  agent_provider?: string
  agent_configured?: boolean
}

export interface ApiErrorBody {
  error: {
    code: string
    message: string
    request_id?: string
    fields?: Array<{ field: string; message: string }>
  }
}

export interface SseEnvelope<T = unknown> {
  event_id: number
  type: string
  space_id: string | null
  actor_id: string | null
  payload: T
  created_at: string
}

export interface APIToken {
  id: string
  user_id: string
  name: string
  token_prefix: string
  scopes: string[]
  expires_at: string | null
  last_used_at: string | null
  created_at: string
  revoked_at: string | null
}

export interface APITokenCreated {
  token: string
  api_token: APIToken
}


export interface PostSecret {
  id: string
  post_id: string
  created_by: Author
  recipients: string[]
  recipient_count: number
  encrypted_payload?: string
  created_at: string
}

export interface MCPServerInfo {
  id: string
  name: string
}

export interface MailAccount {
  id: string
  kind: 'imap' | 'pop3'
  host: string
  port: number
  username: string
  mailbox: string
  last_uidvalidity: number
  last_uid: number
  last_poll_at?: string | null
  last_error?: string | null
  created_at: string
}

export interface MailOutboxItem {
  id: string
  to_email: string
  subject: string
  status: string
  attempts: number
  last_error?: string | null
  created_at: string
}

export interface MailStats {
  processed: number
  failed: number
  quarantined: number
  outbox: number
  outbox_sent: number
  outbox_failed: number
}

export interface MailStatus {
  enabled: boolean
  address: string
  contact: string
  default_space: string
  policy: 'open' | 'domain' | 'allowlist' | 'quarantine'
  allowed_domains: string[]
  require_dkim: boolean
  max_message_bytes: number
  inbound_driver: 'imap' | 'pop3'
  host: string
  port: number
  username: string
  mailbox: string
  tls: boolean
  poll_seconds: number
  outbound_enabled: boolean
  outbound_from: string
  account?: MailAccount | null
  stats?: MailStats | null
}

export interface MailQuarantineItem {
  id: string
  message_id: string
  from_email: string
  subject: string
  reason: string
  created_at: string
}


export interface EmailCard {
  id: string
  post_id?: string
  comment_id?: string
  created_by: Author
  to: string[]
  cc: string[]
  bcc_count: number
  subject: string
  body_md: string
  status: 'draft' | 'queued' | 'sent' | 'failed'
  draft?: boolean
  created_at: string
  updated_at: string
}


export interface AgentTool {
  name: string
  description: string
  write: boolean
}

export interface AgentToolsResponse {
  items: AgentTool[]
  default: string[]
}
