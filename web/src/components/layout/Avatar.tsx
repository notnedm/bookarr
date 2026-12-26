import type { UserDTO } from '../../api/types'

export function Avatar({ user, className = 'size-9' }: { user: Pick<UserDTO, 'username' | 'avatar'>; className?: string }) {
  return user.avatar ? (
    <img src={user.avatar} alt="" referrerPolicy="no-referrer" className={`shrink-0 rounded-full object-cover ring-1 ring-gray-600 ${className}`} />
  ) : (
    <span aria-hidden className={`flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-indigo-600 to-purple-600 text-sm font-bold text-white uppercase ${className}`}>
      {user.username.slice(0, 1)}
    </span>
  )
}
