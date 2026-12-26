import useSWR, { mutate } from 'swr'
import { useAuth } from '../auth/AuthProvider'
import { api } from './client'
import { useLiveConnected } from './live'
import { Permission, type ConversionDTO, type NotificationDTO, type Page } from './types'

const FALLBACK_POLL_MS = 15_000

/** Matches every SWR key that starts with prefix. */
export const keysStartingWith = (prefix: string) => (key: unknown) => typeof key === 'string' && key.startsWith(prefix)

export const isActiveConversion = (c: ConversionDTO) => c.status === 'queued' || c.status === 'running'

/**
 * Conversions visible to the user (own; all with MANAGE_LIBRARY), kept current
 * by live events.
 */
export function useConversions() {
  const connected = useLiveConnected()
  const manager = useAuth().can(Permission.ManageLibrary)
  return useSWR<ConversionDTO[]>('conversions', {
    refreshInterval: (list) => {
      if (!connected) return FALLBACK_POLL_MS
      // Other users' jobs moving up the queue raise no event for non-managers.
      return !manager && list?.some((c) => c.status === 'queued') ? FALLBACK_POLL_MS : 0
    },
  })
}

export function useUnreadCount() {
  const connected = useLiveConnected()
  return useSWR<{ count: number }>('notifications/unread-count', { refreshInterval: connected ? 0 : FALLBACK_POLL_MS }).data?.count ?? 0
}

export const useNotifications = () => useSWR<Page<NotificationDTO>>('notifications?take=20')

export const revalidateNotifications = () => mutate(keysStartingWith('notifications'))

export async function markNotificationsRead(body: { ids: number[] } | { all: true }) {
  await api.post('notifications/read', body)
  await revalidateNotifications()
}
