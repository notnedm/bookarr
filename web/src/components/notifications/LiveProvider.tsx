import { useEffect, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { mutate } from 'swr'
import { apiUrl } from '../../api/client'
import { connectLive, LiveContext } from '../../api/live'
import { keysStartingWith, revalidateNotifications } from '../../api/liveHooks'
import { hasPermission, Permission, type ConversionDTO, type LiveEventType, type NotificationDTO, type UserDTO } from '../../api/types'
import { useToast } from '../ui/Toast'

const isBookKey = keysStartingWith('book/')
const isRequestsKey = keysStartingWith('requests')

function applyConversion(type: LiveEventType, conversion: ConversionDTO) {
  // A progress tick of an already running job only patches the cached list.
  // Anything else moves queue positions or book state, so refetch those.
  let tickOnly = false
  void mutate<ConversionDTO[]>(
    'conversions',
    (list) => {
      if (!list) return list
      const index = list.findIndex((c) => c.id === conversion.id)
      if (index < 0) return [conversion, ...list]
      tickOnly = type === 'conversion.progress' && list[index].status === 'running'
      return list.with(index, conversion)
    },
    { revalidate: false },
  )
  if (tickOnly) return
  void mutate('conversions')
  void mutate(`library/${conversion.bookId}`)
  void mutate(isBookKey)
}

/** Events may have been missed while disconnected. */
function revalidateLive() {
  void revalidateNotifications()
  void mutate('conversions')
  void mutate('queue')
  void mutate('badges')
  void mutate(isRequestsKey)
  void mutate(isBookKey)
}

/** Owns the event stream of the signed-in user: toasts and cache updates. */
export function LiveProvider({ user, children }: { user: UserDTO; children: ReactNode }) {
  const [connected, setConnected] = useState(false)
  const toast = useToast()
  const navigate = useNavigate()
  const userId = user.id
  const canDownload = hasPermission(user, Permission.Download)

  useEffect(() => {
    let dropped = false
    const close = connectLive({
      onOpen: () => {
        setConnected(true)
        if (dropped) revalidateLive()
        dropped = false
      },
      onClose: () => {
        // An expired session also drops the stream; this redirects to login.
        if (!dropped) void mutate('auth/me')
        dropped = true
        setConnected(false)
      },
      onEvent: (type, data) => {
        switch (type) {
          case 'notification': {
            const { type: kind, title, body, link } = data as NotificationDTO
            void revalidateNotifications()
            // Announced by conversion.completed, which carries the file to download.
            if (kind === 'conversion.completed') break
            toast.notify({
              kind: kind === 'conversion.failed' || kind === 'request.declined' ? 'error' : 'success',
              title,
              message: body,
              action: link ? { label: 'View', onClick: () => void navigate(link) } : undefined,
            })
            break
          }
          case 'request.updated':
            void mutate(isRequestsKey)
            void mutate(isBookKey)
            void mutate('badges')
            break
          case 'download.updated':
            void mutate('queue')
            void mutate('badges')
            break
          default: {
            const conversion = data as ConversionDTO
            applyConversion(type, conversion)
            if (type === 'conversion.completed' && conversion.requestedBy?.id === userId) {
              toast.notify({
                kind: 'success',
                title: 'Kindle copy ready',
                message: conversion.bookTitle,
                action:
                  conversion.fileId && canDownload
                    ? { label: 'Download', href: apiUrl(`files/${conversion.fileId}/download`) }
                    : undefined,
              })
            }
          }
        }
      },
    })
    return () => {
      close()
      setConnected(false)
    }
  }, [userId, canDownload, toast, navigate])

  return <LiveContext.Provider value={connected}>{children}</LiveContext.Provider>
}
