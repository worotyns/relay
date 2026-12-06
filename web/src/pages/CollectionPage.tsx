import { useMemo, useState, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router-dom'
import {
  ArrowLeft,
  ArrowUpDown,
  Database,
  ExternalLink,
  Filter,
  Pencil,
  Plus,
  Trash2,
} from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { useUI } from '../app/UIContext'
import { collectionsApi, errorMessage } from '../lib/api'
import {
  displayValue,
  draftToItem,
  emptyItemDraft,
  fieldKind,
  itemToDraft,
  schemaProperties,
} from '../lib/collections'
import type {
  Collection,
  CollectionItem,
  CollectionQueryRequest,
  CollectionSort,
  JsonSchema,
} from '../lib/types'
import { relativeTime } from '../lib/utils'
import { ConfirmDialog, Dialog } from '../components/Dialog'

interface FilterState {
  field: string
  value: string
}

export function CollectionPage() {
  const { slug = '', collection = '' } = useParams<{ slug: string; collection: string }>()
  const { spaces, user } = useAuth()
  const { toast } = useUI()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const space = spaces.find((s) => s.slug === slug)
  const canWrite = Boolean(user?.is_instance_admin || space?.role === 'admin' || space?.role === 'member')
  const canAdmin = Boolean(user?.is_instance_admin || space?.role === 'admin')

  const [filter, setFilter] = useState<FilterState | null>(null)
  const [filterField, setFilterField] = useState('')
  const [filterValue, setFilterValue] = useState('')
  const [sort, setSort] = useState<CollectionSort>({ field: 'created_at', dir: 'desc' })
  const [editing, setEditing] = useState<{ item?: CollectionItem } | null>(null)
  const [schemaEditing, setSchemaEditing] = useState(false)
  const [deletingItem, setDeletingItem] = useState<CollectionItem | null>(null)
  const [deletingCollection, setDeletingCollection] = useState(false)
  const [busy, setBusy] = useState(false)

  const collectionQuery = useQuery({
    queryKey: ['collection', slug, collection],
    enabled: Boolean(slug && collection && space),
    queryFn: ({ signal }) => collectionsApi.get(slug, collection, signal),
  })
  const data = collectionQuery.data
  const fields = useMemo(() => schemaProperties(data?.schema), [data?.schema])
  const fieldNames = fields.map(([key]) => key)
  const sortFields = ['created_at', 'updated_at', ...fieldNames]

  const resultQuery = useQuery({
    queryKey: ['collection-query', slug, collection, filter, sort],
    enabled: Boolean(slug && collection && data),
    queryFn: ({ signal }) =>
      collectionsApi.query(
        slug,
        collection,
        buildQuery(data?.schema, filter, sort),
        signal,
      ),
  })

  if (!space) {
    return (
      <div>
        <h1 className="sr-only">Collection</h1>
        <div className="banner banner-red mt-6">Space #{slug} does not exist.</div>
      </div>
    )
  }

  if (collectionQuery.isLoading) return <div className="empty-state">loading collection…</div>
  if (collectionQuery.error || !data) {
    return (
      <div>
        <Link to={`/s/${slug}/collections`} className="thread-back">
          <ArrowLeft size={12} /> collections
        </Link>
        <div className="banner banner-red mt-4">{errorMessage(collectionQuery.error)}</div>
      </div>
    )
  }

  const items = resultQuery.data?.items ?? []
  const total = resultQuery.data?.total ?? data.item_count
  const canModify = (item: CollectionItem) =>
    Boolean(user?.is_instance_admin || canAdmin || item.created_by.id === user?.id)

  const applyFilter = () => {
    if (!filterField || !filterValue.trim()) {
      setFilter(null)
      return
    }
    setFilter({ field: filterField, value: filterValue.trim() })
  }

  const deleteItem = async () => {
    if (!deletingItem) return
    setBusy(true)
    try {
      await collectionsApi.deleteItem(deletingItem.id)
      toast('Item deleted.')
      setDeletingItem(null)
      await queryClient.invalidateQueries({ queryKey: ['collection-query', slug, collection] })
      await queryClient.invalidateQueries({ queryKey: ['collection', slug, collection] })
    } catch (err) {
      toast(errorMessage(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  const deleteCollection = async () => {
    setBusy(true)
    try {
      await collectionsApi.remove(slug, collection)
      toast(`Collection #${collection} archived.`)
      setDeletingCollection(false)
      await queryClient.invalidateQueries({ queryKey: ['collections', slug] })
      navigate(`/s/${slug}/collections`)
    } catch (err) {
      toast(errorMessage(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div>
      <div className="page-head">
        <div className="min-w-0">
          <Link to={`/s/${slug}/collections`} className="thread-back">
            <ArrowLeft size={12} /> collections
          </Link>
          <div className="mt-1 flex items-center gap-2">
            <Database size={14} className="text-cyan" />
            <h1 className="truncate">{data.name}</h1>
            <span className="text-[10px] text-faint">#{data.slug}</span>
          </div>
          <div className="coll-subline">
            {data.description || 'no description'} · {total} items · schema v{data.current_schema_version}
          </div>
        </div>
        <div className="flex items-center gap-2">
          {canWrite && (
            <button type="button" className="btn btn-sm btn-primary" onClick={() => setEditing({})}>
              <Plus size={11} /> item
            </button>
          )}
          {canAdmin && (
            <>
              <button type="button" className="btn btn-sm" onClick={() => setSchemaEditing(true)}>
                <Pencil size={11} /> schema
              </button>
              <button
                type="button"
                className="btn btn-sm btn-danger"
                onClick={() => setDeletingCollection(true)}
              >
                <Trash2 size={11} />
              </button>
            </>
          )}
        </div>
      </div>

      <details className="coll-schema-block">
        <summary>
          schema v{data.current_schema_version} · {fields.length} fields
        </summary>
        <pre className="mono-block coll-schema">{JSON.stringify(data.schema, null, 2)}</pre>
      </details>

      <div className="coll-controls">
        <Filter size={11} className="text-faint" />
        <select
          value={filterField}
          onChange={(e) => setFilterField(e.target.value)}
          aria-label="Filter field"
        >
          <option value="">filter field…</option>
          {fields.map(([key]) => (
            <option key={key} value={key}>
              {key}
            </option>
          ))}
        </select>
        <input
          value={filterValue}
          onChange={(e) => setFilterValue(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') applyFilter()
          }}
          placeholder="equals…"
          aria-label="Filter value"
        />
        <button type="button" className="btn btn-sm" onClick={applyFilter}>
          apply
        </button>
        {filter && (
          <button
            type="button"
            className="btn btn-sm btn-ghost"
            onClick={() => {
              setFilter(null)
              setFilterField('')
              setFilterValue('')
            }}
          >
            clear
          </button>
        )}
        <span className="flex-1" />
        <ArrowUpDown size={11} className="text-faint" />
        <select
          value={sort.field}
          onChange={(e) => setSort({ ...sort, field: e.target.value })}
          aria-label="Sort field"
        >
          {sortFields.map((field) => (
            <option key={field} value={field}>
              {field}
            </option>
          ))}
        </select>
        <select
          value={sort.dir}
          onChange={(e) => setSort({ ...sort, dir: e.target.value as 'asc' | 'desc' })}
          aria-label="Sort direction"
        >
          <option value="desc">desc</option>
          <option value="asc">asc</option>
        </select>
      </div>

      {resultQuery.error && <div className="banner banner-red mt-2">{errorMessage(resultQuery.error)}</div>}

      {items.length === 0 && !resultQuery.isLoading ? (
        <div className="empty-state">
          {filter ? 'No items match this filter.' : 'No items yet.'}
        </div>
      ) : (
        <div className="coll-table-wrap">
          <table className="coll-table">
            <thead>
              <tr>
                {fields.map(([key]) => (
                  <th key={key}>{key}</th>
                ))}
                <th>created</th>
                <th>source</th>
                <th aria-label="actions" />
              </tr>
            </thead>
            <tbody>
              {items.map((item) => (
                <tr key={item.id}>
                  {fields.map(([key]) => (
                    <td key={key} className="coll-cell" title={displayValue(item.item[key])}>
                      {displayValue(item.item[key])}
                    </td>
                  ))}
                  <td className="text-faint whitespace-nowrap" title={item.created_at}>
                    {relativeTime(item.created_at)}
                  </td>
                  <td>
                    {item.source_post_id ? (
                      <Link
                        to={`/s/${slug}/p/${item.source_post_id}`}
                        className="inline-flex items-center gap-1 text-[10px]"
                        title="Source post"
                      >
                        post <ExternalLink size={9} />
                      </Link>
                    ) : (
                      <span className="text-faint text-[10px]">—</span>
                    )}
                  </td>
                  <td className="whitespace-nowrap">
                    {canModify(item) && (
                      <span className="inline-flex gap-1">
                        <button
                          type="button"
                          className="btn btn-icon"
                          title="Edit item"
                          onClick={() => setEditing({ item })}
                        >
                          <Pencil size={11} />
                        </button>
                        <button
                          type="button"
                          className="btn btn-icon"
                          title="Delete item"
                          onClick={() => setDeletingItem(item)}
                        >
                          <Trash2 size={11} />
                        </button>
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {editing && (
        <ItemDialog
          key={editing.item?.id ?? 'new'}
          slug={slug}
          collection={data}
          item={editing.item}
          open
          onClose={() => setEditing(null)}
        />
      )}

      <SchemaDialog
        key={data.current_schema_version}
        slug={slug}
        collection={data}
        open={schemaEditing}
        onClose={() => setSchemaEditing(false)}
      />

      <ConfirmDialog
        open={Boolean(deletingItem)}
        title="Delete item"
        message="Soft-delete this item from the collection?"
        confirmLabel="delete"
        danger
        busy={busy}
        onConfirm={() => void deleteItem()}
        onCancel={() => setDeletingItem(null)}
      />

      <ConfirmDialog
        open={deletingCollection}
        title="Archive collection"
        message="Archive this collection? Its items are kept but it disappears from the Space."
        confirmLabel="archive"
        danger
        busy={busy}
        onConfirm={() => void deleteCollection()}
        onCancel={() => setDeletingCollection(false)}
      />
    </div>
  )
}

function buildQuery(
  schema: JsonSchema | undefined,
  filter: FilterState | null,
  sort: CollectionSort,
): CollectionQueryRequest {
  const body: CollectionQueryRequest = {
    limit: 100,
    offset: 0,
    sort: [sort],
    aggregate: [{ op: 'count' }],
  }
  if (!filter) return body
  const fields = schemaProperties(schema)
  const field = fields.find(([key]) => key === filter.field)?.[1]
  const kind = field ? fieldKind(field) : 'string'
  let value: unknown = filter.value
  if (kind === 'number' || kind === 'integer') {
    const num = Number(filter.value)
    if (Number.isFinite(num)) value = num
  } else if (kind === 'boolean') {
    value = filter.value === 'true'
  }
  body.filter = { [filter.field]: value }
  return body
}

function ItemDialog({
  slug,
  collection,
  item,
  open,
  onClose,
}: {
  slug: string
  collection: Collection
  item?: CollectionItem
  open: boolean
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const fields = useMemo(() => schemaProperties(collection.schema), [collection.schema])
  const required = useMemo(() => {
    const names = collection.schema.required
    return Array.isArray(names) ? names.filter((n): n is string => typeof n === 'string') : []
  }, [collection.schema])
  const [draft, setDraft] = useState<Record<string, string>>(() =>
    item ? itemToDraft(fields, item.item) : emptyItemDraft(fields),
  )
  const [rawMode, setRawMode] = useState(false)
  const [rawText, setRawText] = useState(() => JSON.stringify(item?.item ?? {}, null, 2))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    let payload: Record<string, unknown>
    if (rawMode) {
      try {
        const parsed = JSON.parse(rawText)
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          throw new Error('Item must be a JSON object.')
        }
        payload = parsed as Record<string, unknown>
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Item is not valid JSON.')
        return
      }
    } else {
      const result = draftToItem(fields, draft)
      if (result.error || !result.item) {
        setError(result.error ?? 'Item is empty.')
        return
      }
      payload = result.item
    }
    setBusy(true)
    try {
      if (item) {
        await collectionsApi.updateItem(item.id, payload)
        toast('Item saved.', 'success')
      } else {
        await collectionsApi.addItem(slug, collection.slug, payload)
        toast('Item added.', 'success')
      }
      await queryClient.invalidateQueries({ queryKey: ['collection-query', slug, collection.slug] })
      await queryClient.invalidateQueries({ queryKey: ['collection', slug, collection.slug] })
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
      onClose={busy ? () => undefined : onClose}
      title={item ? 'Edit item' : 'Add item'}
      description={`#${collection.slug} · validated against schema v${item?.schema_version ?? collection.current_schema_version}`}
      size="wide"
    >
      <form onSubmit={submit}>
        <div className="mb-2 flex items-center justify-between">
          <span className="text-[10px] text-faint">
            {rawMode ? 'raw JSON' : 'generated fields'}
          </span>
          <button type="button" className="btn btn-sm btn-ghost" onClick={() => setRawMode((v) => !v)}>
            {rawMode ? 'use fields' : 'use raw JSON'}
          </button>
        </div>
        {rawMode ? (
          <div className="field">
            <label htmlFor="item-raw">Item JSON</label>
            <textarea
              id="item-raw"
              className="coll-schema-input"
              value={rawText}
              onChange={(e) => setRawText(e.target.value)}
              rows={12}
              spellCheck={false}
            />
          </div>
        ) : (
          <>
            {fields.map(([key, field]) => (
              <ItemField
                key={key}
                name={key}
                field={field}
                required={required.includes(key)}
                value={draft[key] ?? ''}
                onChange={(value) => setDraft((prev) => ({ ...prev, [key]: value }))}
              />
            ))}
            {fields.some(([, field]) => fieldKind(field) === 'other') && (
              <p className="field-help">Nested or unsupported fields are only editable with raw JSON.</p>
            )}
            {fields.length === 0 && (
              <p className="field-help">This schema has no simple properties. Use raw JSON.</p>
            )}
          </>
        )}
        {error && <div className="banner banner-red mt-2">{error}</div>}
        <div className="mt-3 flex justify-end gap-2">
          <button type="button" className="btn" onClick={onClose} disabled={busy}>
            cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={busy}>
            {busy ? 'saving…' : item ? 'save item' : 'add item'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}

function ItemField({
  name,
  field,
  required,
  value,
  onChange,
}: {
  name: string
  field: Record<string, unknown>
  required: boolean
  value: string
  onChange: (value: string) => void
}) {
  const kind = fieldKind(field)
  if (kind === 'other') return null
  const description = typeof field.description === 'string' ? field.description : ''
  return (
    <div className="field">
      <label htmlFor={`item-field-${name}`}>
        {name}
        {required && <span className="text-pink"> *</span>}
        {description && <span className="text-faint"> — {description}</span>}
      </label>
      {kind === 'enum' ? (
        <select id={`item-field-${name}`} value={value} onChange={(e) => onChange(e.target.value)}>
          <option value="">—</option>
          {(field.enum as string[]).map((option) => (
            <option key={option} value={option}>
              {option}
            </option>
          ))}
        </select>
      ) : kind === 'boolean' ? (
        <label className="checkbox-row m-0">
          <input
            type="checkbox"
            checked={value === 'true'}
            onChange={(e) => onChange(e.target.checked ? 'true' : 'false')}
          />
          <span className="text-[11px]">{value === 'true' ? 'true' : 'false'}</span>
        </label>
      ) : (
        <input
          id={`item-field-${name}`}
          type={kind === 'date' ? 'date' : kind === 'number' || kind === 'integer' ? 'number' : 'text'}
          step={kind === 'number' ? 'any' : undefined}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </div>
  )
}

function SchemaDialog({
  slug,
  collection,
  open,
  onClose,
}: {
  slug: string
  collection: Collection
  open: boolean
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const { toast } = useUI()
  const [text, setText] = useState(() => JSON.stringify(collection.schema, null, 2))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    setError(null)
    let schema: JsonSchema
    try {
      const parsed = JSON.parse(text)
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
      await collectionsApi.update(slug, collection.slug, { schema })
      await queryClient.invalidateQueries({ queryKey: ['collection', slug, collection.slug] })
      await queryClient.invalidateQueries({ queryKey: ['collections', slug] })
      toast('Schema saved as a new version.', 'success')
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
      onClose={busy ? () => undefined : onClose}
      title={`Edit schema · v${collection.current_schema_version}`}
      description="Saving appends a new schema version. Existing items keep their old version and are not rewritten."
      size="wide"
    >
      <form onSubmit={submit}>
        <div className="field">
          <label htmlFor="collection-schema-edit">JSON Schema</label>
          <textarea
            id="collection-schema-edit"
            className="coll-schema-input"
            value={text}
            onChange={(e) => setText(e.target.value)}
            rows={16}
            spellCheck={false}
          />
        </div>
        {error && <div className="banner banner-red">{error}</div>}
        <div className="flex justify-end gap-2">
          <button type="button" className="btn" onClick={onClose} disabled={busy}>
            cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={busy}>
            {busy ? 'saving…' : 'save new version'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}
