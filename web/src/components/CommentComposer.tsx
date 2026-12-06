import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useUI } from '../app/UIContext'
import { Database, FileText, Mail, Send, X } from 'lucide-react'
import { api, collectionsApi, errorMessage } from '../lib/api'
import { artifactReference, detectArtifactToken, filterArtifacts } from '../lib/artifactAutocomplete'
import { collectionReference, detectCollectionToken, filterCollections } from '../lib/collectionAutocomplete'
import { SLASH_COMMANDS } from '../lib/slashCommands'
import type { Artifact, Author, Comment, Member, Page, SpaceAgent } from '../lib/types'
import { cn } from '../lib/utils'
import { MailComposerDialog } from './MailComposerDialog'

const MAX_COMMENT = 10_000

interface CommentComposerProps {
  postId: string
  spaceSlug: string
  target: Comment | null
  /** The post author, used to warn when a reply will also be emailed. */
  postAuthor?: Author
  postContent?: string
  /** Prefill an @mention when composing a fresh thread reply (agent posts). */
  mentionAuthor?: string
  onClearTarget: () => void
  onPosted?: () => void
  autoFocus?: boolean
  focusSignal?: number
  /** Align with full-bleed post rows on the thread page. */
  bleed?: boolean
  /** Inline "reply with agent": the text is a prompt, not a public comment. */
  agentMode?: boolean
}

type SuggestionKind = 'mention' | 'artifact' | 'collection' | 'command'

interface Suggestion {
  kind: SuggestionKind
  query: string
  start: number
  end: number
}

interface Mentionable {
  username: string
  display_name: string
  kind: string
}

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
  if (artifact) return { kind: 'artifact', ...artifact }
  const collection = detectCollectionToken(text, caret)
  if (collection) return { kind: 'collection', ...collection }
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

export function CommentComposer({
  postId,
  spaceSlug,
  target,
  postAuthor,
  postContent,
  mentionAuthor,
  onClearTarget,
  onPosted,
  autoFocus,
  focusSignal,
  bleed,
  agentMode,
}: CommentComposerProps) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const [content, setContent] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [suggestion, setSuggestion] = useState<Suggestion | null>(null)
  const [active, setActive] = useState(0)
  const [mailOpen, setMailOpen] = useState(false)
  const [emailPreview, setEmailPreview] = useState(false)
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const prefilled = useRef<string | null>(null)

  const membersQuery = useQuery({
    queryKey: ['members', spaceSlug],
    queryFn: () => api.get<Page<Member>>(`/spaces/${spaceSlug}/members`),
    staleTime: 60_000,
  })
  const agentsQuery = useQuery({
    queryKey: ['space-agents', spaceSlug],
    queryFn: () => api.get<Page<SpaceAgent>>(`/spaces/${spaceSlug}/agents`),
    staleTime: 60_000,
  })
  const artifactsQuery = useQuery({
    queryKey: ['artifacts', spaceSlug],
    queryFn: () => api.get<Page<Artifact>>(`/spaces/${spaceSlug}/artifacts`),
    staleTime: 30_000,
  })
  const collectionsQuery = useQuery({
    queryKey: ['collections', spaceSlug],
    queryFn: () => collectionsApi.list(spaceSlug),
    staleTime: 30_000,
  })

  const emailRecipients = useMemo(() => {
    const seen = new Set<string>()
    const out: Author[] = []
    for (const author of [target?.author, postAuthor]) {
      if (!author || author.user_type !== 'guest' || !author.email || seen.has(author.id)) continue
      seen.add(author.id)
      out.push(author)
    }
    return out
  }, [target, postAuthor])

  const emailSubject = useMemo(() => {
    const line = (postContent ?? '')
      .trim()
      .split('\n')[0]
      .replace(/^#+\s*/, '')
      .slice(0, 90)
    return line ? `Re: ${line}` : 'Re:'
  }, [postContent])

  const mentionables = useMemo<Mentionable[]>(() => {
    const seen = new Set<string>()
    const out: Mentionable[] = []
    for (const member of membersQuery.data?.items ?? []) {
      const u = member.user
      if (seen.has(u.username)) continue
      seen.add(u.username)
      out.push({ username: u.username, display_name: u.display_name, kind: u.user_type })
    }
    for (const sa of agentsQuery.data?.items ?? []) {
      if (!sa.enabled) continue
      const u = sa.agent
      if (seen.has(u.username)) continue
      seen.add(u.username)
      out.push({ username: u.username, display_name: u.display_name, kind: 'agent' })
    }
    return out
  }, [membersQuery.data, agentsQuery.data])

  const mentionOptions = useMemo(() => {
    if (suggestion?.kind !== 'mention') return []
    const q = suggestion.query
    return mentionables
      .filter((m) => !q || m.username.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q))
      .slice(0, 6)
  }, [mentionables, suggestion])
  const artifactOptions = useMemo(() => {
    if (suggestion?.kind !== 'artifact') return []
    return filterArtifacts(artifactsQuery.data?.items ?? [], suggestion.query)
  }, [artifactsQuery.data, suggestion])
  const collectionOptions = useMemo(() => {
    if (suggestion?.kind !== 'collection') return []
    return filterCollections(collectionsQuery.data?.items ?? [], suggestion.query)
  }, [collectionsQuery.data, suggestion])

  const commandOptions = useMemo(() => {
    if (suggestion?.kind !== 'command') return []
    return SLASH_COMMANDS.filter((cmd) => !suggestion.query || cmd.name.startsWith(suggestion.query))
  }, [suggestion])

  const optionCount =
    suggestion?.kind === 'mention'
      ? mentionOptions.length
      : suggestion?.kind === 'artifact'
        ? artifactOptions.length
        : suggestion?.kind === 'collection'
          ? collectionOptions.length
          : commandOptions.length

  useEffect(() => {
    setActive(0)
  }, [suggestion?.query, suggestion?.kind])

  // Replying to someone should trigger them even when the typing box starts
  // without an @. A visible mention also matches the "replying to" label.
  useEffect(() => {
    if (!agentMode) return
    setContent((current) => (current.trim() ? current : '@'))
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      el.focus()
      el.setSelectionRange(1, 1)
      setSuggestion(detectSuggestion('@', 1))
    })
    // Only when the agent editor is opened.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [agentMode])

  useEffect(() => {
    if (agentMode) return
    const username =
      target?.author.user_type === 'guest' ? mentionAuthor : (target?.author.username ?? mentionAuthor)
    if (!username || prefilled.current === username) return
    prefilled.current = username
    setContent((prev) => (prev.trim() ? prev : `@${username} `))
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      el.focus()
      el.setSelectionRange(el.value.length, el.value.length)
    })
  }, [target?.id, target?.author.username, mentionAuthor])

  useEffect(() => {
    if (target || autoFocus || focusSignal) textareaRef.current?.focus()
  }, [target, autoFocus, focusSignal])

  useLayoutEffect(() => {
    const el = textareaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 220)}px`
  }, [content])

  const submit = async () => {
    const text = content.trim()
    if (!text || busy) return
    if (content.length > MAX_COMMENT) return
    setError(null)
    if (agentMode) {
      const match = /(?:^|\s)@([a-zA-Z0-9_-]+)/.exec(text)
      const username = match?.[1]?.toLowerCase()
      const selected = (agentsQuery.data?.items ?? []).find(
        (item) => item.enabled && item.agent.username === username,
      )
      if (!selected) {
        setError('Mention an enabled agent, for example @writer.')
        return
      }
      if (!target) {
        setError('Reply target is missing.')
        return
      }
      setBusy(true)
      try {
        await api.post(`/posts/${postId}/agent-comments`, {
          agent_id: selected.agent.id,
          parent_id: target.id,
          content: text,
        })
        setContent('')
        setSuggestion(null)
        onClearTarget()
        await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
        await queryClient.invalidateQueries({ queryKey: ['posts'] })
        onPosted?.()
        toast('Comment posted. The agent is preparing a draft.', 'success')
      } catch (err) {
        setError(errorMessage(err))
      } finally {
        setBusy(false)
      }
      return
    }
    setBusy(true)
    try {
      await api.post(`/posts/${postId}/comments`, {
        content: text,
        parent_id: target?.id ?? null,
      })
      setContent('')
      setSuggestion(null)
      onClearTarget()
      await queryClient.invalidateQueries({ queryKey: ['thread', postId] })
      await queryClient.invalidateQueries({ queryKey: ['posts'] })
      onPosted?.()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const replaceRange = (start: number, end: number, text: string) => {
    const next = content.slice(0, start) + text + content.slice(end)
    setContent(next)
    setSuggestion(null)
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      el.focus()
      el.setSelectionRange(start + text.length, start + text.length)
    })
  }

  const choose = (index: number) => {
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

  const updateSuggestions = (value: string, caret: number) => {
    setSuggestion(detectSuggestion(value, caret))
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (suggestion && optionCount > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault()
        setActive((index) => (index + 1) % optionCount)
        return
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault()
        setActive((index) => (index - 1 + optionCount) % optionCount)
        return
      }
      if (event.key === 'Enter' || event.key === 'Tab') {
        event.preventDefault()
        choose(active)
        return
      }
      if (event.key === 'Escape') {
        event.preventDefault()
        setSuggestion(null)
        return
      }
    }
    if (event.key === 'Escape') {
      event.stopPropagation()
      if (target) onClearTarget()
      else textareaRef.current?.blur()
    }
    if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
      event.preventDefault()
      void submit()
    }
  }

  return (
    <div className={cn('composer mt-3', bleed && 'composer-bleed')}>
      {target && !agentMode && (
        <div className="reply-target">
          <span>
            replying to <span className="text-pink">@{target.author.username}</span>
          </span>
          <button type="button" onClick={onClearTarget} aria-label="Cancel reply target">
            <X size={11} />
          </button>
        </div>
      )}
      {emailRecipients.length > 0 && (
        <div className="reply-email-banner">
          <Mail size={11} />
          <span>
            This reply will also be emailed to{' '}
            {emailRecipients.map((author) => `${author.display_name} (${author.email})`).join(', ')}.
          </span>
          <button type="button" onClick={() => setEmailPreview((value) => !value)}>
            {emailPreview ? 'hide preview' : 'preview'}
          </button>
        </div>
      )}
      {emailRecipients.length > 0 && emailPreview && (
        <div className="reply-email-preview">
          <div className="reply-email-meta">
            <span>
              <span className="text-faint">to</span> {emailRecipients.map((author) => author.email).join(', ')}
            </span>
            <span>
              <span className="text-faint">subject</span> {emailSubject}
            </span>
          </div>
          <pre className="reply-email-body">{content.trim() || '(write a reply to preview the email body)'}</pre>
        </div>
      )}
      <label htmlFor={`thread-composer-${postId}`} className="sr-only">
        Reply
      </label>
      <textarea
        id={`thread-composer-${postId}`}
        ref={textareaRef}
        rows={1}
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
        placeholder={
          agentMode
            ? 'Mention @agent and describe the email reply you want…'
            : target
              ? `Reply to @${target.author.username}…`
              : 'Reply to this thread…'
        }
        aria-describedby={`thread-hint-${postId}`}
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
                : suggestion.kind === 'collection'
                  ? 'Collections'
                  : 'Commands'
          }
        >
          <div className="composer-suggest-head">
            {suggestion.kind}
            <span className="ml-auto text-[9px] text-faint">↑↓ · enter</span>
          </div>
          {suggestion.kind === 'mention'
            ? mentionOptions.map((person, index) => (
                <button
                  type="button"
                  key={person.username}
                  role="option"
                  aria-selected={index === active}
                  className={cn('composer-suggest-item', index === active && 'active')}
                  onMouseDown={(event) => {
                    event.preventDefault()
                    choose(index)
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
                    aria-selected={index === active}
                    className={cn('composer-suggest-item', index === active && 'active')}
                    onMouseDown={(event) => {
                      event.preventDefault()
                      choose(index)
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
                      aria-selected={index === active}
                      className={cn('composer-suggest-item', index === active && 'active')}
                      onMouseDown={(event) => {
                        event.preventDefault()
                        choose(index)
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
                        aria-selected={index === active}
                        className={cn('composer-suggest-item', index === active && 'active')}
                        onMouseDown={(event) => {
                          event.preventDefault()
                          choose(index)
                        }}
                      >
                        <Icon size={12} className="text-cyan" />
                        <span className="text-fg">/{command.name}</span>
                        <span className="ml-auto truncate text-[10px] text-faint">{command.label}</span>
                      </button>
                    )
                  })}
        </div>
      )}
      {error && <div className="mt-1 text-[10.5px] text-red">{error}</div>}
      <div className="composer-bar">
        <span className="composer-hint" id={`thread-hint-${postId}`}>
          {agentMode ? '@ agent · ⌘↵ ask agent' : '@ · $ · % · / · ⌘↵ reply'}
        </span>
        <span className="spacer" />
        {content.length > MAX_COMMENT - 1000 && (
          <span className={content.length > MAX_COMMENT ? 'composer-status over' : 'composer-status'}>
            {content.length} / {MAX_COMMENT}
          </span>
        )}
        <button
          type="button"
          className="btn btn-primary btn-sm"
          onClick={() => void submit()}
          disabled={busy || !content.trim() || content.length > MAX_COMMENT}
        >
          <Send size={12} />
          {busy ? 'working…' : agentMode ? 'ask agent' : 'reply'}
        </button>
      </div>
      <MailComposerDialog
        open={mailOpen}
        spaceSlug={spaceSlug}
        postId={postId}
        parentId={target?.id}
        onClose={() => setMailOpen(false)}
        onSent={() => {
          void queryClient.invalidateQueries({ queryKey: ['thread', postId] })
          void queryClient.invalidateQueries({ queryKey: ['posts'] })
        }}
      />
    </div>
  )
}
