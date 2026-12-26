import { useCallback, useEffect, useRef, useState } from 'react'
import { api, errorMessage } from '../api/client'
import type { UserDTO } from '../api/types'

const POLL_INTERVAL_MS = 1500
const TIMEOUT_MS = 5 * 60 * 1000
// Polls still made after the popup closes, in case the PIN was claimed just before.
const POLLS_AFTER_CLOSE = 3

interface Pin {
  id: number
  code: string
  authUrl: string
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

/** "Sign in with Plex" PIN flow. Call login() directly from a click handler. */
export function usePlexLogin(onSuccess: (user: UserDTO) => void) {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // Bumped to abandon an in-flight attempt (new attempt or unmount).
  const attempt = useRef(0)

  useEffect(
    () => () => {
      attempt.current++
    },
    [],
  )

  const login = useCallback(async () => {
    const current = ++attempt.current
    setError(null)
    // Must open synchronously inside the click to get past popup blockers.
    const popup = window.open('about:blank', 'plex', 'width=600,height=700')
    if (!popup) {
      setError('Your browser blocked the Plex window. Allow pop-ups for this site and try again.')
      return
    }
    setPending(true)
    try {
      const pin = await api.post<Pin>('auth/plex/pin')
      popup.opener = null
      popup.location.href = pin.authUrl
      const deadline = Date.now() + TIMEOUT_MS
      let closedPolls = 0
      while (Date.now() < deadline) {
        await sleep(POLL_INTERVAL_MS)
        if (attempt.current !== current) return
        const result = await api.post<UserDTO | { pending: true }>(`auth/plex/pin/${pin.id}/check`)
        if (attempt.current !== current) return
        if (!('pending' in result)) {
          popup.close()
          onSuccess(result)
          return
        }
        if (popup.closed && ++closedPolls >= POLLS_AFTER_CLOSE) {
          throw new Error('The Plex window was closed before sign-in finished.')
        }
      }
      throw new Error('Plex sign-in timed out. Please try again.')
    } catch (e) {
      popup.close()
      if (attempt.current === current) setError(errorMessage(e))
    } finally {
      if (attempt.current === current) setPending(false)
    }
  }, [onSuccess])

  return { login, pending, error }
}
