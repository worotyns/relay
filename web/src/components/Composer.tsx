import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Code2, Database, FileText, GitBranch, ListTodo, LockKeyhole, Mail, Minus, Paperclip, Send, Table2, X } from 'lucide-react'
import { api, ApiError, collectionsApi, errorMessage } from '../lib/api'
import { artifactReference, detectArtifactToken, filterArtifacts } from '../lib/artifactAutocomplete'
import { collectionReference, detectCollectionToken, filterCollections } from '../lib/collectionAutocomplete'
import { clearDraft, getDraft, saveDraft } from '../lib/db'
import { queuePost } from '../lib/outbox'
import type { Artifact, Attachment, Member, Page, Post, Space, SpaceAgent } from '../lib/types'
import { cn, formatBytes, isImage, uuidv7 } from '../lib/utils'
import { useOnline } from '../lib/useOnline'
import { useUI } from '../app/UIContext'
import { SecretDialog, type StagedSecret } from './SecretDialog'
import { MailComposerDialog } from './MailComposerDialog'

const MAX_CHARS = 20_000
const MAX_ATTACHMENTS = 10
const MAX_FILE_BYTES = 8 * 1024 * 1024

type Suggestion = {
  kind: 'mention' | 'command' | 'artifact' | 'collection'
  query: string
  start: number
  end: number
}

interface Mentionable {
  username: string
  display_name: string
  kind: 'human' | 'agent' | 'guest'
}

interface SlashCommand {
  name: string
  label: string
  hint: string
  icon: typeof ListTodo
  insert: string
}

const SLASH_COMMANDS: SlashCommand[] = [
  { name: 'todo', label: 'todo item', hint: '- [ ] task', icon: ListTodo, insert: '- [ ] ' },
  { name: 'code', label: 'code block', hint: '```', icon: Code2, insert: '```\n\n```' },
  { name: 'mermaid', label: 'mermaid diagram', hint: 'flowchart', icon: GitBranch, insert: '```mermaid\nflowchart LR\n  idea --> ship\n```' },
  { name: 'table', label: 'table', hint: '| a | b |', icon: Table2, insert: '| column | column |\n| --- | --- |\n| value | value |' },
  { name: 'mail', label: 'send email', hint: 'to, subject, body', icon: Mail, insert: '' },
  { name: 'divider', label: 'divider', hint: '---', icon: Minus, insert: '---' },
]

function detectSuggestion(text: string, caret: number): Suggestion | null {
  const before = text.slice(0, caret)
  const mention = /(?:^|[\s(])@([a-zA-Z0-9_-]*)$/.exec(before)
  if (mention) {
    return {
      kind: 'mention',
      query: mention[1].toLowerCase(),
      start: caret - mention[1].length - 1,
      end: caret,
    }
  }
  const artifact = detectArtifactToken(text, caret)
  if (artifact) {
    return { kind: 'artifact', ...artifact }
  }
  const collection = detectCollectionToken(text, caret)
  if (collection) {
    return { kind: 'collection', ...collection }
  }
  const command = /(?:^|\n)\/([a-z-]*)$/.exec(before)
  if (command) {
    return {
      kind: 'command',
      query: command[1].toLowerCase(),
      start: caret - command[1].length - 1,
      end: caret,
    }
  }
  return null
}

interface ComposerProps {
  space: Space
  placeholder?: string
  autoFocus?: boolean
  onPosted?: (post: Post) => void
}

export function Composer({ space, placeholder, autoFocus, onPosted }: ComposerProps) {
  const queryClient = useQueryClient()
  const online = useOnline()
  const { toast } = useUI()
  const [content, setContent] = useState('')
  const [draftReady, setDraftReady] = useState(false)
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [uploads, setUploads] = useState<Array<{ name: string; size: number }>>([])
  const [pendingSecrets, setPendingSecrets] = useState<StagedSecret[]>([])
  const [secretOpen, setSecretOpen] = useState(false)
  const [mailOpen, setMailOpen] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [suggestion, setSuggestion] = useState<Suggestion | null>(null)
  const [activeSuggestion, setActiveSuggestion] = useState(0)
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileRef = useRef<HTMLInputElement>(null)

  const membersQuery = useQuery({
    queryKey: ['members', space.slug],
    queryFn: () => api.get<Page<Member>>(`/spaces/${space.slug}/members`),
    staleTime: 60_000,
  })
  const spaceAgentsQuery = useQuery({
    queryKey: ['space-agents', space.slug],
    queryFn: () => api.get<Page<SpaceAgent>>(`/spaces/${space.slug}/agents`),
    staleTime: 60_000,
  })
  const artifactsQuery = useQuery({
    queryKey: ['artifacts', space.slug],
    queryFn: () => api.get<Page<Artifact>>(`/spaces/${space.slug}/artifacts`),
    staleTime: 30_000,
  })
  const collectionsQuery = useQuery({
    queryKey: ['collections', space.slug],
    queryFn: () => collectionsApi.list(space.slug),
    staleTime: 30_000,
  })

  const mentionables = useMemo<Mentionable[]>(() => {
    const seen = new Set<string>()
    const out: Mentionable[] = []
    for (const member of membersQuery.data?.items ?? []) {
      const u = member.user
      if (!seen.has(u.username)) {
        seen.add(u.username)
        out.push({ username: u.username, display_name: u.display_name, kind: u.user_type })
      }
    }
    for (const sa of spaceAgentsQuery.data?.items ?? []) {
      if (!sa.enabled) continue
      const u = sa.agent
      if (!seen.has(u.username)) {
        seen.add(u.username)
        out.push({ username: u.username, display_name: u.display_name, kind: 'agent' })
      }
    }
    return out
  }, [membersQuery.data, spaceAgentsQuery.data])

  const mentionOptions = useMemo(() => {
    if (suggestion?.kind !== 'mention') return []
    const q = suggestion.query
    return mentionables
      .filter((m) => !q || m.username.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q))
      .slice(0, 6)
  }, [mentionables, suggestion])

  const commandOptions = useMemo(() => {
    if (suggestion?.kind !== 'command') return []
    return SLASH_COMMANDS.filter((cmd) => !suggestion.query || cmd.name.startsWith(suggestion.query))
  }, [suggestion])

  const artifactOptions = useMemo(() => {
    if (suggestion?.kind !== 'artifact') return []
    return filterArtifacts(artifactsQuery.data?.items ?? [], suggestion.query)
  }, [artifactsQuery.data, suggestion])

  const collectionOptions = useMemo(() => {
    if (suggestion?.kind !== 'collection') return []
    return filterCollections(collectionsQuery.data?.items ?? [], suggestion.query)
  }, [collectionsQuery.data, suggestion])

  const optionCount =
    suggestion?.kind === 'mention'
      ? mentionOptions.length
      : suggestion?.kind === 'artifact'
        ? artifactOptions.length
        : suggestion?.kind === 'collection'
          ? collectionOptions.length
          : commandOptions.length

  useEffect(() => {
    setActiveSuggestion(0)
  }, [suggestion?.query, suggestion?.kind])

  const updateSuggestions = (value: string, caret: number) => {
    setSuggestion(detectSuggestion(value, caret))
  }

  const replaceRange = (start: number, end: number, text: string, caret?: number) => {
    const next = content.slice(0, start) + text + content.slice(end)
    setContent(next)
    setSuggestion(null)
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      const pos = caret ?? start + text.length
      el.focus()
      el.setSelectionRange(pos, pos)
    })
  }

  const chooseSuggestion = (index: number) => {
    if (!suggestion) return
    if (suggestion.kind === 'mention') {
      const person = mentionOptions[index]
      if (!person) return
      replaceRange(suggestion.start, suggestion.end, `@${person.username} `)
    } else if (suggestion.kind === 'artifact') {
      const artifact = artifactOptions[index]
      if (!artifact) return
      replaceRange(suggestion.start, suggestion.end, artifactReference(artifact.slug))
    } else if (suggestion.kind === 'collection') {
      const collection = collectionOptions[index]
      if (!collection) return
      replaceRange(suggestion.start, suggestion.end, collectionReference(collection.slug))
    } else {
      const command = commandOptions[index]
      if (!command) return
      if (command.name === 'mail') {
        replaceRange(suggestion.start, suggestion.end, '')
        setMailOpen(true)
        return
      }
      replaceRange(suggestion.start, suggestion.end, command.insert)
    }
  }

  useEffect(() => {
    let alive = true
    setDraftReady(false)
    setContent('')
    setAttachments([])
    getDraft(space.slug)
      .then((draft) => {
        if (!alive) return
        if (draft?.content) setContent(draft.content)
      })
      .catch(() => undefined)
      .finally(() => {
        if (alive) setDraftReady(true)
      })
    return () => {
      alive = false
    }
  }, [space.slug])

  // Debounced IndexedDB draft persistence: one draft per Space.
  useEffect(() => {
    if (!draftReady) return
    const timer = setTimeout(() => {
      void saveDraft(space.slug, content).catch(() => undefined)
    }, 300)
    return () => clearTimeout(timer)
  }, [content, draftReady, space.slug])

  useLayoutEffect(() => {
    const el = textareaRef.current
    if (!el) return
    el.style.height = 'auto'
    const max = Math.max(120, window.innerHeight * 0.42)
    el.style.height = `${Math.min(el.scrollHeight, max)}px`
  }, [content])

  const focusComposer = useCallback(() => {
    const el = textareaRef.current
    if (!el) return
    el.focus()
    el.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  }, [])

  useEffect(() => {
    const handler = () => focusComposer()
    window.addEventListener('relay:compose', handler)
    return () => window.removeEventListener('relay:compose', handler)
  }, [focusComposer])

  useEffect(() => {
    if (autoFocus) focusComposer()
  }, [autoFocus, focusComposer])

  const uploadFiles = async (files: FileList | null) => {
    if (!files || files.length === 0) return
    setError(null)
    if (!online) {
      setError('Attachments need a connection. Your text will queue offline.')
      return
    }
    const room = MAX_ATTACHMENTS - attachments.length - uploads.length
    const selected = Array.from(files).slice(0, Math.max(0, room))
    if (selected.length === 0) {
      setError(`At most ${MAX_ATTACHMENTS} attachments.`)
      return
    }
    for (const file of selected) {
      if (file.size > MAX_FILE_BYTES) {
        setError(`${file.name} is larger than 8 MB.`)
        continue
      }
      setUploads((items) => [...items, { name: file.name, size: file.size }])
      try {
        const form = new FormData()
        form.append('file', file)
        const attachment = await api.upload<Attachment>('/media', form)
        setAttachments((items) => [...items, attachment])
      } catch (err) {
        setError(errorMessage(err))
      } finally {
        setUploads((items) => items.filter((u) => u.name !== file.name || u.size !== file.size))
      }
    }
    if (fileRef.current) fileRef.current.value = ''
  }

  const removeAttachment = (id: string) => {
    setAttachments((items) => items.filter((a) => a.id !== id))
  }

  const reset = () => {
    setContent('')
    setAttachments([])
    setPendingSecrets([])
    setError(null)
    void clearDraft(space.slug).catch(() => undefined)
    if (fileRef.current) fileRef.current.value = ''
  }

  const submit = async () => {
    if (busy) return
    const text = content.trim() || (pendingSecrets.length > 0 && attachments.length === 0 ? '🔒 encrypted secret' : '')
    if (!text && attachments.length === 0) return
    if (content.length > MAX_CHARS) return
    if (!online && pendingSecrets.length > 0) {
      setError('Secrets need a connection. Remove the staged secret to queue text offline.')
      return
    }
    setBusy(true)
    setError(null)
    const attachmentIds = attachments.map((a) => a.id)
    const idempotencyKey = uuidv7()
    try {
      if (!online) {
        await queuePost({ spaceSlug: space.slug, content: text, attachmentIds, idempotencyKey })
        reset()
        toast('Queued. It will send when you reconnect.', 'success')
        return
      }
      const post = await api.post<Post>(
        `/spaces/${space.slug}/posts`,
        { content: text, attachment_ids: attachmentIds },
        { idempotencyKey },
      )
      let secretFailures = 0
      for (const secret of pendingSecrets) {
        try {
          await api.post(`/posts/${post.id}/secrets`, {
            encrypted_payload: secret.encrypted_payload,
            recipients: secret.recipients,
          })
        } catch {
          secretFailures++
        }
      }
      reset()
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      if (secretFailures > 0) {
        toast(`${secretFailures} secret(s) could not be attached. Add them from the post menu.`, 'error')
      }
      onPosted?.(post)
    } catch (err) {
      if (err instanceof ApiError && err.status === 0) {
        await queuePost({ spaceSlug: space.slug, content: text, attachmentIds, idempotencyKey })
        reset()
        toast('Network lost — post queued locally.', 'default')
      } else {
        setError(errorMessage(err))
      }
    } finally {
      setBusy(false)
    }
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (suggestion && optionCount > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault()
        setActiveSuggestion((n) => (n + 1) % optionCount)
        return
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault()
        setActiveSuggestion((n) => (n - 1 + optionCount) % optionCount)
        return
      }
      if ((event.key === 'Enter' || event.key === 'Tab') && !event.metaKey && !event.ctrlKey) {
        event.preventDefault()
        chooseSuggestion(activeSuggestion)
        return
      }
      if (event.key === 'Escape') {
        event.preventDefault()
        setSuggestion(null)
        return
      }
    }
    if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
      event.preventDefault()
      void submit()
    }
  }

  const totalCount = content.length
  const nearLimit = totalCount > MAX_CHARS - 2000
  const overLimit = totalCount > MAX_CHARS

  return (
    <div className="composer composer-bleed">
      <label htmlFor={`composer-${space.slug}`} className="sr-only">
        New post in {space.name}
      </label>
      <textarea
        id={`composer-${space.slug}`}
        ref={textareaRef}
        value={content}
        onChange={(e) => {
          setContent(e.target.value)
          updateSuggestions(e.target.value, e.target.selectionStart)
        }}
        onKeyDown={onKeyDown}
        onClick={(e) => updateSuggestions(content, e.currentTarget.selectionStart)}
        onKeyUp={(e) => {
          if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) {
            updateSuggestions(content, e.currentTarget.selectionStart)
          }
        }}
        onBlur={() => setSuggestion(null)}
        placeholder={placeholder ?? `What's happening in #${space.slug}?`}
        rows={1}
        aria-describedby="composer-hint"
      />
      {suggestion && optionCount > 0 && (
        <div
          className="composer-suggest"
          role="listbox"
          aria-label={
            suggestion.kind === 'mention'
              ? 'Mentions'
              : suggestion.kind === 'artifact'
                ? 'Artifacts'
                : 'Commands'
          }
        >
          <div className="composer-suggest-head">
            {suggestion.kind === 'mention'
              ? 'mention'
              : suggestion.kind === 'artifact'
                ? 'artifact'
                : suggestion.kind === 'collection'
                  ? 'collection'
                  : 'command'}
            <span className="ml-auto text-[9px] text-faint">↑↓ · enter</span>
          </div>
          {suggestion.kind === 'mention'
            ? mentionOptions.map((person, index) => (
                <button
                  type="button"
                  key={person.username}
                  role="option"
                  aria-selected={index === activeSuggestion}
                  className={cn('composer-suggest-item', index === activeSuggestion && 'active')}
                  onMouseDown={(event) => {
                    event.preventDefault()
                    chooseSuggestion(index)
                  }}
                >
                  <span className="text-purple">@</span>
                  <span className="text-fg">{person.username}</span>
                  {person.kind === 'agent' && <span className="agent-pill">AGENT</span>}
                  <span className="ml-auto truncate text-[10px] text-faint">{person.display_name}</span>
                </button>
              ))
            : suggestion.kind === 'artifact'
              ? artifactOptions.map((artifact, index) => (
                  <button
                    type="button"
                    key={artifact.id}
                    role="option"
                    aria-selected={index === activeSuggestion}
                    className={cn('composer-suggest-item', index === activeSuggestion && 'active')}
                    onMouseDown={(event) => {
                      event.preventDefault()
                      chooseSuggestion(index)
                    }}
                  >
                    <FileText size={12} className="text-cyan" />
                    <span className="text-fg">${artifact.slug}.md</span>
                    <span className="ml-auto truncate text-[10px] text-faint">{artifact.title}</span>
                  </button>
                ))
              : suggestion.kind === 'collection'
                ? collectionOptions.map((collection, index) => (
                    <button
                      type="button"
                      key={collection.id}
                      role="option"
                      aria-selected={index === activeSuggestion}
                      className={cn('composer-suggest-item', index === activeSuggestion && 'active')}
                      onMouseDown={(event) => {
                        event.preventDefault()
                        chooseSuggestion(index)
                      }}
                    >
                      <Database size={12} className="text-cyan" />
                      <span className="text-fg">%{collection.slug}</span>
                      <span className="ml-auto truncate text-[10px] text-faint">
                        {collection.name} · {collection.item_count} items
                      </span>
                    </button>
                  ))
                : commandOptions.map((command, index) => {
                  const Icon = command.icon
                  return (
                    <button
                      type="button"
                      key={command.name}
                      role="option"
                      aria-selected={index === activeSuggestion}
                      className={cn('composer-suggest-item', index === activeSuggestion && 'active')}
                      onMouseDown={(event) => {
                        event.preventDefault()
                        chooseSuggestion(index)
                      }}
                    >
                      <Icon size={12} className="text-cyan" />
                      <span className="text-fg">/{command.name}</span>
                      <span className="text-[10px] text-faint">{command.label}</span>
                      <span className="ml-auto text-[10px] text-faint">{command.hint}</span>
                    </button>
                  )
                })}
        </div>
      )}

      {(attachments.length > 0 || uploads.length > 0 || pendingSecrets.length > 0) && (
        <div className="mb-1 flex flex-wrap gap-1.5 pt-1">
          {attachments.map((attachment) => (
            <span key={attachment.id} className="composer-chip">
              {isImage(attachment.mime_type) ? '▧' : '▤'}
              <span className="chip-name">{attachment.filename}</span>
              <span className="text-[9px] text-faint">{formatBytes(attachment.size_bytes)}</span>
              <button
                type="button"
                className="chip-x"
                onClick={() => removeAttachment(attachment.id)}
                aria-label={`Remove ${attachment.filename}`}
              >
                <X size={11} />
              </button>
            </span>
          ))}
          {uploads.map((upload) => (
            <span key={`${upload.name}-${upload.size}`} className="composer-chip opacity-70">
              <span className="chip-name">{upload.name}</span>
              <span className="text-[9px] text-yellow">uploading…</span>
            </span>
          ))}
          {pendingSecrets.map((secret, index) => (
            <span key={`${secret.label}-${index}`} className="composer-chip">
              <LockKeyhole size={11} className="text-purple" />
              <span className="chip-name">{secret.label}</span>
              <span className="text-[9px] text-faint">{secret.recipientCount} keys</span>
              <button
                type="button"
                className="chip-x"
                onClick={() => setPendingSecrets((items) => items.filter((_, i) => i !== index))}
                aria-label="Remove secret"
              >
                <X size={11} />
              </button>
            </span>
          ))}
        </div>
      )}
      {error && <div className="mb-1 mt-1 text-[10.5px] text-red">{error}</div>}
      <div className="composer-bar">
        <button
          type="button"
          className="btn btn-icon"
          onClick={() => fileRef.current?.click()}
          disabled={!online}
          title={online ? 'Attach a file' : 'Attachments need a connection'}
          aria-label="Attach a file"
        >
          <Paperclip size={14} />
        </button>
        <button
          type="button"
          className="btn btn-icon"
          onClick={() => setSecretOpen(true)}
          disabled={!online}
          title={online ? 'Add encrypted secret' : 'Secrets need a connection'}
          aria-label="Add encrypted secret"
        >
          <LockKeyhole size={14} />
        </button>
        <input
          ref={fileRef}
          type="file"
          multiple
          hidden
          accept="image/png,image/jpeg,image/gif,image/webp,application/pdf,text/plain,text/markdown,application/zip"
          onChange={(e) => void uploadFiles(e.target.files)}
        />
        {!online && <span className="text-[10px] text-yellow">offline · will queue</span>}
        <span className="spacer" />
        {nearLimit && (
          <span className={cn('composer-status', overLimit && 'over')} aria-live="polite">
            {totalCount.toLocaleString()} / {MAX_CHARS.toLocaleString()}
          </span>
        )}
        <span className="composer-hint" id="composer-hint">
          @ mention · $ artifact · % collection · / command · ⌘↵ post
        </span>
        <button
          type="button"
          className="btn btn-primary btn-sm"
          onClick={() => void submit()}
          disabled={busy || overLimit || (!content.trim() && attachments.length === 0)}
        >
          <Send size={12} />
          {busy ? 'posting…' : 'post'}
        </button>
      </div>
      <SecretDialog
        open={secretOpen}
        space={space}
        onClose={() => setSecretOpen(false)}
        onStaged={(secret) => setPendingSecrets((items) => [...items, secret])}
      />
      <MailComposerDialog
        open={mailOpen}
        space={space}
        onClose={() => setMailOpen(false)}
        onSent={() => void queryClient.invalidateQueries({ queryKey: ['posts'] })}
      />
    </div>
  )
}
