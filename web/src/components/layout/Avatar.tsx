import { useState } from 'react'
import type { UserDTO } from '../../api/types'
import { imageSrc } from '../../lib/imageSrc'

export function Avatar({ user, className = 'size-9' }: { user: Pick<UserDTO, 'username' | 'avatar'>; className?: string }) {
  // SSO avatars can live on hosts the image proxy refuses, so fall back to the original, then to the initial.
  const [failed, setFailed] = useState<string[]>([])
  const src = user.avatar && [imageSrc(user.avatar), user.avatar].find((url) => !failed.includes(url))
  return src ? (
    <img
      src={src}
      alt=""
      referrerPolicy="no-referrer"
      onError={() => setFailed((urls) => [...urls, src])}
      className={`shrink-0 rounded-full object-cover ring-1 ring-gray-600 ${className}`}
    />
  ) : (
    <span aria-hidden className={`flex shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-indigo-600 to-purple-600 text-sm font-bold text-white uppercase ${className}`}>
      {user.username.slice(0, 1)}
    </span>
  )
}
