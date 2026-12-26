import useSWR, { mutate } from 'swr'
import { apiUrl } from './client'

export interface ListenTrack {
  index: number
  fileId: number
  name: string
  mime: string
  size: number
  durationSeconds: number
  offsetSeconds: number
}

export interface ListenChapter {
  title: string
  startSeconds: number
  endSeconds: number
}

export interface ListenProgress {
  positionSeconds: number
  finished: boolean
  updatedAt: string
}

interface ListenBook {
  mediaId: number
  bookId: number
  foreignId: string
  title: string
  authors: string[]
  coverUrl: string
  durationSeconds: number
}

/** GET listen/{mediaId}. */
export interface ListenDTO extends ListenBook {
  narrators: string[]
  tracks: ListenTrack[]
  chapters: ListenChapter[]
  progress?: ListenProgress
}

/** One row of GET me/listening. */
export type ListeningItem = ListenBook & ListenProgress

export const useListen = (mediaId: number) =>
  useSWR<ListenDTO>(mediaId > 0 ? `listen/${mediaId}` : null, { revalidateOnFocus: false })

export const useListening = (enabled: boolean) => useSWR<ListeningItem[]>(enabled ? 'me/listening' : null)

/** The file id busts cached copies when a file is replaced. */
export const trackUrl = (mediaId: number, track: ListenTrack) => apiUrl(`listen/${mediaId}/tracks/${track.index}?v=${track.fileId}`)

/*
 * Every saved position is also kept here: it is replayed when the server could
 * not be reached, and it wins over an older cached response when resuming
 * offline.
 */
interface LocalProgress extends ListenProgress {
  synced: boolean
}

const STORE = 'bookarr.listen.progress.v1'
const MAX_SYNCED = 100

function readStore(): Record<string, LocalProgress> {
  try {
    return JSON.parse(localStorage.getItem(STORE) ?? '{}') as Record<string, LocalProgress>
  } catch {
    return {}
  }
}

function writeStore(key: string, entry: LocalProgress) {
  const store = readStore()
  delete store[key] // re-inserting keeps the keys in write order
  store[key] = entry
  const synced = Object.keys(store).filter((k) => store[k].synced)
  for (const old of synced.slice(0, -MAX_SYNCED)) delete store[old]
  try {
    localStorage.setItem(STORE, JSON.stringify(store))
  } catch {
    // Storage full or blocked: the server still gets the position while online.
  }
}

async function send(userId: number, mediaId: number, entry: LocalProgress) {
  const { positionSeconds, finished, updatedAt } = entry
  let status: number
  try {
    const response = await fetch(apiUrl(`listen/${mediaId}/progress`), {
      method: 'PUT',
      credentials: 'same-origin',
      keepalive: true, // survives the page being closed
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ positionSeconds, finished, updatedAt }),
    })
    status = response.status
  } catch {
    return // offline: replayed later
  }
  // A rejection that will not change is dropped; an expired session or a
  // server error is retried.
  if (status >= 500 || status === 401 || status === 429) return
  const key = `${userId}:${mediaId}`
  if (readStore()[key]?.updatedAt === updatedAt) writeStore(key, { ...entry, synced: true })
  void mutate('me/listening')
}

export function saveProgress(userId: number, mediaId: number, positionSeconds: number, finished: boolean) {
  const entry = { positionSeconds, finished, updatedAt: new Date().toISOString(), synced: false }
  writeStore(`${userId}:${mediaId}`, entry)
  void send(userId, mediaId, entry)
}

/** Sends the positions saved while the server was out of reach. */
export async function replayProgress(userId: number) {
  for (const [key, entry] of Object.entries(readStore())) {
    const [user, mediaId] = key.split(':').map(Number)
    if (user === userId && !entry.synced) await send(userId, mediaId, entry)
  }
}

/** Where to resume: the newer of this device's and the server's record. */
export function resumePoint(userId: number, book: ListenDTO): ListenProgress | undefined {
  const local = readStore()[`${userId}:${book.mediaId}`]
  const server = book.progress
  if (!local || (server && Date.parse(server.updatedAt) > Date.parse(local.updatedAt))) return server
  return local
}
