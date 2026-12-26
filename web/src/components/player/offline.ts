import { useSyncExternalStore } from 'react'
import { trackUrl, type ListenDTO } from '../../api/listenHooks'
import { errorMessage } from '../../api/client'
import { AUDIO_CACHE } from './audioCache'

/** An audiobook saved, or partly saved, on this device. */
export interface SavedBook {
  userId: number
  book: ListenDTO
  complete: boolean
}

export interface SaveJob {
  /** Bytes. */
  done: number
  total: number
  running: boolean
  error?: string
}

interface OfflineState {
  saved: Record<string, SavedBook>
  jobs: Record<string, SaveJob>
}

const STORE = 'bookarr.offline.v1'

/** Cache Storage needs a secure context. */
export const offlineSupported = 'caches' in window && 'serviceWorker' in navigator

function readSaved(): Record<string, SavedBook> {
  try {
    return JSON.parse(localStorage.getItem(STORE) ?? '{}') as Record<string, SavedBook>
  } catch {
    return {}
  }
}

let state: OfflineState = { saved: readSaved(), jobs: {} }
const listeners = new Set<() => void>()
const aborts = new Map<string, AbortController>()

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => void listeners.delete(listener)
}

function emit(next: Partial<OfflineState>) {
  state = { ...state, ...next }
  for (const listener of listeners) listener()
}

function setSaved(key: string, entry: SavedBook | undefined) {
  const saved = { ...state.saved }
  if (entry) saved[key] = entry
  else delete saved[key]
  localStorage.setItem(STORE, JSON.stringify(saved))
  emit({ saved })
}

function setJob(key: string, job: SaveJob | undefined) {
  const jobs = { ...state.jobs }
  if (job) jobs[key] = job
  else delete jobs[key]
  emit({ jobs })
}

export const useOffline = () => useSyncExternalStore(subscribe, () => state)

export const offlineKey = (userId: number, mediaId: number) => `${userId}:${mediaId}`

export const bookSize = (book: ListenDTO) => book.tracks.reduce((sum, t) => sum + t.size, 0)

/** Downloads every track into Cache Storage; tracks already there are kept, so saving again resumes. */
export async function saveOffline(userId: number, book: ListenDTO) {
  const key = offlineKey(userId, book.mediaId)
  if (aborts.has(key)) return
  const abort = new AbortController()
  aborts.set(key, abort)
  const total = bookSize(book)
  let done = 0
  let shown = 0
  const report = (bytes: number) => {
    done += bytes
    // Re-rendering per network chunk would be wasted work.
    if (done - shown >= total / 200) {
      shown = done
      setJob(key, { done, total, running: true })
    }
  }
  setJob(key, { done, total, running: true })
  try {
    setSaved(key, { userId, book, complete: false })
    await navigator.storage?.persist?.()
    const cache = await caches.open(AUDIO_CACHE)
    for (const track of book.tracks) {
      const url = trackUrl(book.mediaId, track)
      if (await cache.match(url, { ignoreVary: true })) {
        report(track.size)
        continue
      }
      const response = await fetch(url, { credentials: 'same-origin', signal: abort.signal })
      if (response.status !== 200 || !response.body) throw new Error(`Download failed (${response.status})`)
      const counter = new TransformStream<Uint8Array, Uint8Array>({
        transform(chunk, controller) {
          report(chunk.byteLength)
          controller.enqueue(chunk)
        },
      })
      // Streamed to disk: a whole track is never held in memory.
      await cache.put(url, new Response(response.body.pipeThrough(counter), { headers: response.headers }))
    }
    abort.signal.throwIfAborted() // removed while the last track was stored
    setSaved(key, { userId, book, complete: true })
    setJob(key, undefined)
  } catch (error) {
    if (abort.signal.aborted) return
    const full = error instanceof DOMException && error.name === 'QuotaExceededError'
    setJob(key, { done, total, running: false, error: full ? 'Not enough storage on this device.' : errorMessage(error) })
  } finally {
    aborts.delete(key)
  }
}

/** Cancels a running save and deletes the tracks no other saved entry uses. */
export async function removeOffline(userId: number, mediaId: number) {
  const key = offlineKey(userId, mediaId)
  const entry = state.saved[key]
  aborts.get(key)?.abort()
  setJob(key, undefined)
  if (!entry) return
  setSaved(key, undefined)
  if (Object.values(state.saved).some((other) => other.book.mediaId === mediaId)) return
  const cache = await caches.open(AUDIO_CACHE)
  await Promise.all(entry.book.tracks.map((track) => cache.delete(trackUrl(mediaId, track), { ignoreVary: true })))
}
