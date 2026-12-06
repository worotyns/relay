import { useState, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { Database, Plus } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { collectionsApi, errorMessage } from '../lib/api'
import { schemaProperties } from '../lib/collections'
import type { Collection, JsonSchema } from '../lib/types'
import { pluralize } from '../lib/utils'
import { Dialog } from '../components/Dialog'

const SCHEMA_TEMPLATE = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["name"],
  "properties": {
    "name": { "type": "string" },
    "status": { "type": "string", "enum": ["open", "done"] },
    "amount": { "type": "number" }
  }
}`

export function CollectionsPage() {
  const { slug = '' } = useParams<{ slug: string }>()
  const { spaces, user } = useAuth()
  const space = spaces.find((s) => s.slug === slug)
  const canAdmin = Boolean(user?.is_instance_admin || space?.role === 'admin')
  const [creating, setCreating] = useState(false)

  const query = useQuery({
    queryKey: ['collections', slug],
    enabled: Boolean(slug && space),
    queryFn: () => collectionsApi.list(slug),
  })

  if (!space) {
    return (
      <div>
        <h1 className="sr-only">Collections</h1>
        <div className="banner banner-red mt-6">Space #{slug} does not exist.</div>
      </div>
    )
  }

  const items = query.data?.items ?? []

  return (
    <div>
      <div className="page-head">
        <div className="flex items-center gap-2">
          <Database size={14} className="text-cyan" />
          <h1>collections</h1>
          <span className="text-[10px] text-faint">#{space.slug}</span>
        </div>
        {canAdmin && (
          <button type="button" className="btn btn-sm btn-primary" onClick={() => setCreating(true)}>
            <Plus size={11} /> new collection
          </button>
        )}
      </div>

      {query.isLoading && <div className="empty-state">loading collections…</div>}
      {query.error && <div className="banner banner-red mt-3">{errorMessage(query.error)}</div>}

      {!query.isLoading && !query.error && items.length === 0 && (
        <div className="empty-state">
          No collections yet. {canAdmin ? 'Define a JSON Schema to start one.' : 'A Space admin can create one.'}
        </div>
      )}

      {items.length > 0 && (
        <div className="coll-list">
          {items.map((collection) => (
            <CollectionRow key={collection.id} collection={collection} slug={slug} />
          ))}
        </div>
      )}

      {canAdmin && (
        <CreateCollectionDialog
          slug={slug}
          open={creating}
          onClose={() => setCreating(false)}
        />
      )}
    </div>
  )
}

function CollectionRow({ collection, slug }: { collection: Collection; slug: string }) {
  const props = schemaProperties(collection.schema)
  return (
    <Link
      to={`/s/${slug}/collections/${collection.slug}`}
      className="coll-row"
    >
      <div className="coll-row-main">
        <div className="coll-row-title">
          <span className="text-fg">{collection.name}</span>
          <span className="text-faint">#{collection.slug}</span>
        </div>
        <div className="coll-row-desc">{collection.description || 'no description'}</div>
      </div>
      <div className="coll-row-meta">
        <span>{pluralize(collection.item_count, 'item')}</span>
        <span>schema v{collection.current_schema_version}</span>
        <span className="text-faint">{props.length} fields</span>
      </div>
    </Link>
  )
}

function CreateCollectionDialog({
  slug,
  open,
  onClose,
}: {
  slug: string
  open: boolean
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const [name, setName] = useState('')
  const [collectionSlug, setCollectionSlug] = useState('')
  const [description, setDescription] = useState('')
  const [schemaText, setSchemaText] = useState(SCHEMA_TEMPLATE)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const close = () => {
    if (busy) return
    setError(null)
    onClose()
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    let schema: JsonSchema
    try {
      const parsed = JSON.parse(schemaText)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        throw new Error('Schema must be a JSON object.')
      }
      schema = parsed as JsonSchema
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Schema is not valid JSON.')
      return
    }
    setBusy(true)
    try {
      const created = await collectionsApi.create(slug, {
        slug: collectionSlug.trim(),
        name: name.trim(),
        description: description.trim(),
        schema,
      })
      await queryClient.invalidateQueries({ queryKey: ['collections', slug] })
      toast(`Collection #${created.slug} created.`, 'success')
      setName('')
      setCollectionSlug('')
      setDescription('')
      setSchemaText(SCHEMA_TEMPLATE)
      onClose()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onClose={close}
      title="New collection"
      description="A JSON Schema defines the contract. Agents and members can only add matching items."
      size="wide"
    >
      <form onSubmit={submit}>
        <div className="field-row">
          <div className="field">
            <label htmlFor="collection-name">Name</label>
            <input
              id="collection-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Contacts"
              maxLength={80}
              required
            />
          </div>
          <div className="field">
            <label htmlFor="collection-slug">Slug</label>
            <input
              id="collection-slug"
              value={collectionSlug}
              onChange={(e) => setCollectionSlug(e.target.value.toLowerCase())}
              placeholder="contacts"
              maxLength={40}
              pattern="[a-z0-9][a-z0-9-]{1,39}"
              required
            />
          </div>
        </div>
        <div className="field">
          <label htmlFor="collection-description">Description</label>
          <input
            id="collection-description"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Who and what this dataset tracks"
            maxLength={500}
          />
        </div>
        <div className="field">
          <label htmlFor="collection-schema">JSON Schema (2020-12)</label>
          <textarea
            id="collection-schema"
            className="coll-schema-input"
            value={schemaText}
            onChange={(e) => setSchemaText(e.target.value)}
            rows={14}
            spellCheck={false}
          />
          <span className="field-help">
            Saving creates schema version 1. Later schema edits append a version; existing items are not rewritten.
          </span>
        </div>
        {error && <div className="banner banner-red">{error}</div>}
        <div className="flex justify-end gap-2">
          <button type="button" className="btn" onClick={close} disabled={busy}>
            cancel
          </button>
          <button
            type="submit"
            className="btn btn-primary"
            disabled={busy || !name.trim() || !collectionSlug.trim()}
          >
            {busy ? 'creating…' : 'create collection'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}
