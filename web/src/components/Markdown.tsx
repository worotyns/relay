import { Children, isValidElement, useEffect, useState, type ReactNode } from 'react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import type { Components } from 'react-markdown'
import type { PluggableList } from 'unified'
import { Link } from 'react-router-dom'
import { Check, Copy } from 'lucide-react'
import { rehypeMentions } from '../lib/mentions'
import { rehypeArtifactRefs } from '../lib/artifactRefs'
import { rehypeCollectionRefs } from '../lib/collectionRefs'
import { useResolvedTheme } from '../lib/theme'
import type { ArtifactRef, CollectionRef } from '../lib/types'

function CodeBlock({ children }: { children?: ReactNode }) {
  const child = Children.toArray(children)[0]
  const className = isValidElement(child)
    ? String((child.props as { className?: string }).className ?? '')
    : ''
  const language = /language-([\w-]+)/.exec(className)?.[1] ?? ''
  const code = isValidElement(child)
    ? String((child.props as { children?: ReactNode }).children ?? '').replace(/\n$/, '')
    : String(children ?? '').replace(/\n$/, '')
  const [copied, setCopied] = useState(false)

  if (language === 'mermaid') return <Mermaid code={code} />

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      // Clipboard permission is optional.
    }
  }

  return (
    <div className="code-block">
      <div className="code-head">
        <span>{language || 'text'}</span>
        <button type="button" onClick={() => void copy()} aria-label="Copy code">
          {copied ? <Check size={11} className="text-green" /> : <Copy size={11} />}
          {copied ? 'copied' : 'copy'}
        </button>
      </div>
      <pre>
        <code>{code}</code>
      </pre>
    </div>
  )
}

function Mermaid({ code }: { code: string }) {
  const [svg, setSvg] = useState('')
  const [error, setError] = useState<string | null>(null)
  const theme = useResolvedTheme()
  const light = theme === 'light'

  useEffect(() => {
    let alive = true
    setError(null)
    // Mermaid renders into a DOM node keyed by id. A fresh id per render keeps
    // React StrictMode's double effect from corrupting the layout/viewBox.
    const renderId = `relay-mermaid-${Math.random().toString(36).slice(2)}`
    // Repair posts created from escaped snippets (literal "\n" without real
    // line breaks); Mermaid needs actual newlines.
    const source = !code.includes('\n') ? code.replace(/\\n/g, '\n') : code
    void (async () => {
      const mermaid = (await import('mermaid')).default
      mermaid.initialize({
        startOnLoad: false,
        securityLevel: 'strict',
        theme: light ? 'default' : 'dark',
        fontFamily: 'Monaspace Argon, monospace',
        flowchart: { useMaxWidth: true, htmlLabels: true },
        sequence: { useMaxWidth: true },
        gantt: { useMaxWidth: true },
        journey: { useMaxWidth: true },
        class: { useMaxWidth: true },
        state: { useMaxWidth: true },
        er: { useMaxWidth: true },
        pie: { useMaxWidth: true },
        themeVariables: light
          ? {
              background: '#FFFFFF',
              primaryColor: '#EDEDF5',
              primaryTextColor: '#21222C',
              lineColor: '#8A8D9F',
              textColor: '#21222C',
            }
          : {
              background: '#282A36',
              primaryColor: '#343746',
              primaryTextColor: '#F8F8F2',
              lineColor: '#6272A4',
              textColor: '#F8F8F2',
            },
      })
      const rendered = await mermaid.render(renderId, source)
      if (alive) setSvg(rendered.svg)
    })().catch((err: unknown) => {
      if (alive) setError(err instanceof Error ? err.message : 'Mermaid render failed.')
    })
    return () => {
      alive = false
    }
  }, [code, light])

  if (error) {
    return (
      <div className="code-block">
        <div className="code-head">
          <span>mermaid · error</span>
        </div>
        <pre>
          <code>{code}</code>
        </pre>
        <div className="mermaid-error">{error}</div>
      </div>
    )
  }
  if (!svg) return <div className="mermaid-loading">rendering diagram…</div>
  return <div className="mermaid" dangerouslySetInnerHTML={{ __html: svg }} />
}

interface MarkdownProps {
  children: string
  usernames?: string[]
  artifacts?: ArtifactRef[]
  collections?: CollectionRef[]
  spaceSlug?: string
  onToggleTask?: (index: number) => void
}

export function Markdown({ children, usernames, artifacts, collections, spaceSlug, onToggleTask }: MarkdownProps) {
  const components: Components = {
    a: ({ children: linkChildren, href, className }) => {
      if (typeof className === 'string' && className.includes('artifact-ref')) {
        return (
          <Link to={href ?? '#'} className="artifact-ref">
            {linkChildren}
          </Link>
        )
      }
      if (typeof className === 'string' && className.includes('collection-ref')) {
        return (
          <Link to={href ?? '#'} className="collection-ref">
            {linkChildren}
          </Link>
        )
      }
      return (
        <a href={href} target="_blank" rel="noreferrer noopener">
          {linkChildren}
        </a>
      )
    },
    img: ({ src, alt }) =>
      typeof src === 'string' ? (
        <img src={src} alt={alt ?? ''} loading="lazy" style={{ maxWidth: '100%', borderRadius: 4 }} />
      ) : null,
    pre: ({ children: preChildren }) => <CodeBlock>{preChildren}</CodeBlock>,
    input: (props) => {
      if (props.type !== 'checkbox') return <input {...props} />
      return (
        <input
          type="checkbox"
          className="task-checkbox"
          checked={Boolean(props.checked)}
          disabled={!onToggleTask}
          aria-label="Toggle task"
          onChange={(event) => {
            if (!onToggleTask) return
            // Derive the index from the committed DOM, not from a render-time
            // counter: React StrictMode rendering would otherwise count
            // discarded renders and send 1, 3, 5… instead of 0, 1, 2…
            const box = event.currentTarget
            const root = box.closest('.markdown')
            const boxes = root
              ? Array.from(root.querySelectorAll<HTMLInputElement>('input.task-checkbox'))
              : []
            const index = boxes.indexOf(box)
            if (index >= 0) onToggleTask(index)
          }}
        />
      )
    },
  }

  const rehypePlugins: PluggableList = []
  if (usernames && usernames.length > 0) {
    rehypePlugins.push([rehypeMentions, { usernames }])
  }
  if (artifacts && artifacts.length > 0) {
    rehypePlugins.push([rehypeArtifactRefs, { artifacts, spaceSlug }])
  }
  if (collections && collections.length > 0) {
    rehypePlugins.push([rehypeCollectionRefs, { collections, spaceSlug }])
  }

  return (
    <div className="markdown">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={rehypePlugins}
        components={components}
        skipHtml
      >
        {children}
      </ReactMarkdown>
    </div>
  )
}
