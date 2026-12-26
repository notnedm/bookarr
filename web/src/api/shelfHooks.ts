import { useSyncExternalStore } from 'react'
import useSWR, { mutate } from 'swr'
import { useAuth } from '../auth/AuthProvider'
import { useToast } from '../components/ui/Toast'
import { api, errorMessage } from './client'
import type { BookDTO, Page, ServerWrappedDTO, ShelfEntry, ShelfItemDTO, ShelfStatus, WrappedDTO } from './types'

export type ShelfSort = 'updated' | 'added' | 'title'

/** PUT me/shelf/{foreignId}. Timestamps are RFC 3339. */
export interface ShelfUpdate {
  status: ShelfStatus
  mediaType?: ShelfEntry['mediaType']
  /** 1..5; 0 clears the rating. */
  rating?: number
  startedAt?: string
  finishedAt?: string
}

export const useShelfList = (status: ShelfStatus, sort: ShelfSort, take: number, skip: number) =>
  useSWR<Page<ShelfItemDTO>>(`me/shelf?status=${status}&sort=${sort}&take=${take}&skip=${skip}`)

export const useShelfCounts = () => useSWR<Record<ShelfStatus, number>>('me/shelf/counts')

export const useWrapped = (year: number) => useSWR<WrappedDTO>(`me/wrapped/${year}`)

/** Server-wide aggregates; pass enabled only for users with MANAGE_USERS. */
export const useServerWrapped = (year: number, enabled: boolean) => useSWR<ServerWrappedDTO>(enabled ? `wrapped/${year}` : null)

/** Patches the entry: omitted fields keep their stored value. */
export const setShelf = (foreignId: string, body: ShelfUpdate) => api.put<ShelfItemDTO>(`me/shelf/${encodeURIComponent(foreignId)}`, body)

export const removeFromShelf = (foreignId: string) => api.del(`me/shelf/${encodeURIComponent(foreignId)}`)

/*
 * A book's shelf state is embedded in many cached responses (infinite lists
 * included, which SWR cannot revalidate by key), so changes made in this tab
 * are kept here and take precedence over BookDTO.shelf.
 */
interface Override {
  /** What the UI shows; null = not on the shelf. */
  entry: ShelfEntry | null
  /** Last state the server acknowledged. */
  confirmed: ShelfEntry | null
  /** Writes to one book run in order. */
  tail: Promise<void>
}

const overrides = new Map<string, Override>()
const listeners = new Set<() => void>()

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => void listeners.delete(listener)
}

function publish(key: string, override: Override) {
  overrides.set(key, override)
  for (const listener of listeners) listener()
}

function revalidate(foreignId: string) {
  const bookKey = `book/${encodeURIComponent(foreignId)}`
  void mutate((key) => typeof key === 'string' && (key === bookKey || key.startsWith('me/shelf') || key.startsWith('me/wrapped/') || key.startsWith('wrapped/')))
}

/** The signed-in user's shelf state for a book, updated optimistically. */
export function useShelf(book: BookDTO) {
  const toast = useToast()
  const userId = useAuth().user.id
  const key = `${userId}:${book.foreignId}`
  const override = useSyncExternalStore(subscribe, () => overrides.get(key))
  const entry = override ? (override.entry ?? undefined) : book.shelf

  function apply(optimistic: ShelfEntry | null, write: () => Promise<ShelfEntry | null>): Promise<boolean> {
    const previous = overrides.get(key)
    const run = (previous?.tail ?? Promise.resolve()).then(async () => {
      try {
        const confirmed = await write()
        const current = overrides.get(key)!
        // A newer write still queued keeps its optimistic state on screen.
        publish(key, { ...current, confirmed, entry: current.tail === tail ? confirmed : current.entry })
        revalidate(book.foreignId)
        return true
      } catch (error) {
        const current = overrides.get(key)!
        if (current.tail === tail) publish(key, { ...current, entry: current.confirmed })
        toast.error(errorMessage(error))
        return false
      }
    })
    const tail: Promise<void> = run.then(() => undefined)
    publish(key, { entry: optimistic, confirmed: previous ? previous.confirmed : (book.shelf ?? null), tail })
    return run
  }

  return {
    entry,
    /** Resolves to false when the server rejected the change (already reported). */
    set: (body: ShelfUpdate) =>
      apply({ addedAt: new Date().toISOString(), ...entry, ...body }, () => setShelf(book.foreignId, body)),
    remove: () =>
      apply(null, async () => {
        await removeFromShelf(book.foreignId)
        return null
      }),
  }
}
