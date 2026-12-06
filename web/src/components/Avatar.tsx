import { apiUrl } from '../lib/api'
import { cn, initials } from '../lib/utils'
import type { Author, User, PublicUser } from '../lib/types'

interface AvatarProps {
  user: Pick<Author, 'display_name' | 'username' | 'avatar_url' | 'user_type'> | User | PublicUser
  size?: number
  className?: string
}

export function Avatar({ user, size = 24, className }: AvatarProps) {
  const isAgent = user.user_type === 'agent'
  const name = user.display_name || user.username
  const avatar = 'avatar_url' in user ? user.avatar_url : null
  return (
    <span
      className={cn('avatar', className)}
      data-agent={isAgent || undefined}
      style={{ width: size, height: size, fontSize: Math.max(9, Math.round(size * 0.4)) }}
      aria-hidden="true"
      title={isAgent ? `${name} (agent)` : name}
    >
      {avatar ? <img src={apiUrl(avatar)} alt="" loading="lazy" /> : initials(name || '?')}
    </span>
  )
}
