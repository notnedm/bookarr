import { createContext, useContext } from 'react'
import { apiUrl } from './client'
import type { LiveEventType } from './types'

const EVENT_TYPES: readonly LiveEventType[] = [
  'conversion.queued',
  'conversion.progress',
  'conversion.completed',
  'conversion.failed',
  'notification',
  'request.updated',
  'download.updated',
]
const MIN_DELAY_MS = 1000
const MAX_DELAY_MS = 30_000

interface LiveHandlers {
  onEvent: (type: LiveEventType, data: unknown) => void
  onOpen: () => void
  onClose: () => void
}

/**
 * Keeps one EventSource on api/v1/events open, reconnecting with exponential
 * backoff. Returns a function that closes it for good.
 */
export function connectLive({ onEvent, onOpen, onClose }: LiveHandlers): () => void {
  if (typeof EventSource === 'undefined') return () => {}
  let source: EventSource
  let timer: number | undefined
  let delay = MIN_DELAY_MS

  function open() {
    source = new EventSource(apiUrl('events'))
    source.onopen = () => {
      delay = MIN_DELAY_MS
      onOpen()
    }
    source.onerror = () => {
      // Replace the built-in fixed-interval retry with our backoff.
      source.close()
      onClose()
      timer = window.setTimeout(open, delay)
      delay = Math.min(delay * 2, MAX_DELAY_MS)
    }
    for (const type of EVENT_TYPES) {
      source.addEventListener(type, (event) => onEvent(type, JSON.parse((event as MessageEvent<string>).data)))
    }
  }

  open()
  return () => {
    window.clearTimeout(timer)
    source.close()
  }
}

export const LiveContext = createContext(false)

/** Whether live events are arriving; poll as a fallback while false. */
export const useLiveConnected = () => useContext(LiveContext)
