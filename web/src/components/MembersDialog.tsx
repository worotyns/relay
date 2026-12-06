import { useState, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { UserMinus, UserPlus } from 'lucide-react'
import { useAuth } from '../app/AuthContext'
import { api, errorMessage } from '../lib/api'
import type { Member, Page } from '../lib/types'
import { Avatar } from './Avatar'
import { Dialog } from './Dialog'

interface MembersDialogProps {
  slug: string | null
  onClose: () => void
  onToast: (message: string) => void
}

const ROLES: Array<'admin' | 'member' | 'readonly'> = ['admin', 'member', 'readonly']

export function MembersDialog({ slug, onClose, onToast }: MembersDialogProps) {
  const { refresh, currentSpace, user } = useAuth()
  const queryClient = useQueryClient()
  const [username, setUsername] = useState('')
  const [role, setRole] = useState<'admin' | 'member' | 'readonly'>('member')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [confirmRemove, setConfirmRemove] = useState<string | null>(null)

  const membersQuery = useQuery({
    queryKey: ['members', slug],
    enabled: Boolean(slug),
    queryFn: () => api.get<Page<Member>>(`/spaces/${slug}/members`),
  })

  const space = slug ? currentSpace(slug) : undefined
  const canManage = Boolean(user?.is_instance_admin || space?.role === 'admin')
  const members = membersQuery.data?.items ?? []

  const refreshAll = async () => {
    await queryClient.invalidateQueries({ queryKey: ['members', slug] })
    await refresh()
  }

  const addMember = async (event: FormEvent) => {
    event.preventDefault()
    if (!slug) return
    setError(null)
    setBusy(true)
    try {
      await api.post(`/spaces/${slug}/members`, { username: username.trim().toLowerCase(), role })
      setUsername('')
      setRole('member')
      await refreshAll()
      onToast('Member added.')
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const updateRole = async (member: Member, nextRole: string) => {
    if (!slug) return
    setError(null)
    try {
      await api.patch(`/spaces/${slug}/members/${member.user.username}`, { role: nextRole })
      await refreshAll()
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  const removeMember = async (member: Member) => {
    if (!slug) return
    setError(null)
    try {
      await api.del(`/spaces/${slug}/members/${member.user.username}`)
      setConfirmRemove(null)
      await refreshAll()
      onToast('Member removed.')
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  return (
    <Dialog
      open={Boolean(slug)}
      onClose={onClose}
      title={`Members${slug ? ` · #${slug}` : ''}`}
      description={canManage ? 'Space admins can add members and change roles.' : 'Read-only view.'}
      size="wide"
    >
      {membersQuery.isLoading ? (
        <div className="py-6 text-center text-[11px] text-faint">loading members…</div>
      ) : membersQuery.isError ? (
        <div className="banner banner-red">{errorMessage(membersQuery.error)}</div>
      ) : (
        <div className="max-h-[46dvh] overflow-auto">
          {members.map((member) => (
            <div key={member.user.id} className="settings-row">
              <Avatar user={member.user} size={24} />
              <div className="settings-row-main">
                <div className="settings-row-title">{member.user.display_name}</div>
                <div className="settings-row-sub">@{member.user.username}</div>
              </div>
              {canManage ? (
                <>
                  <select
                    aria-label={`Role for @${member.user.username}`}
                    className="h-7 rounded border border-border bg-bg px-1.5 text-[11px] text-muted"
                    value={member.role}
                    onChange={(e) => void updateRole(member, e.target.value)}
                  >
                    {ROLES.map((r) => (
                      <option key={r} value={r}>
                        {r}
                      </option>
                    ))}
                  </select>
                  {confirmRemove === member.user.username ? (
                    <span className="flex items-center gap-1">
                      <button className="btn btn-sm btn-danger" onClick={() => void removeMember(member)}>
                        Remove
                      </button>
                      <button className="btn btn-sm" onClick={() => setConfirmRemove(null)}>
                        Cancel
                      </button>
                    </span>
                  ) : (
                    <button
                      className="btn btn-icon btn-sm"
                      aria-label={`Remove @${member.user.username}`}
                      onClick={() => setConfirmRemove(member.user.username)}
                    >
                      <UserMinus size={13} />
                    </button>
                  )}
                </>
              ) : (
                <span className="text-[10px] uppercase tracking-wider text-faint">{member.role}</span>
              )}
            </div>
          ))}
        </div>
      )}

      {canManage && (
        <form className="mt-4 border-t border-border pt-3" onSubmit={addMember}>
          <div className="section-title mb-2">Add member</div>
          <div className="flex gap-2">
            <input
              aria-label="Username"
              className="h-8 flex-1 rounded border border-border bg-bg px-2 text-[12px]"
              placeholder="username"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              required
            />
            <select
              aria-label="Role"
              className="h-8 rounded border border-border bg-bg px-2 text-[11px]"
              value={role}
              onChange={(e) => setRole(e.target.value as typeof role)}
            >
              {ROLES.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
            <button type="submit" className="btn btn-primary" disabled={busy || !username.trim()}>
              <UserPlus size={13} />
              Add
            </button>
          </div>
        </form>
      )}

      {error && <div className="banner banner-red mt-2">{error}</div>}
    </Dialog>
  )
}
