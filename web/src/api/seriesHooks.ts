import useSWR from 'swr'
import { api } from './client'
import type { BookDTO, MediaType, Page, SeriesDTO, WorkRef } from './types'

/** GET queue/{id}/files: a completed or blocked download awaiting review. */
export interface ImportReview {
  downloadId: number
  title: string
  seriesId?: number
  mediaType: MediaType
  files: ReviewFile[]
  candidates: ImportCandidate[]
}

export interface ReviewFile {
  /** Relative to the download root. */
  path: string
  name: string
  size: number
  format: string
  mediaType: MediaType
  /** Top-level folder of a multi-file audiobook; its files all go to one book. */
  group?: string
  suggestion?: { key: string; confidence: number; reason: string }
}

export interface ImportCandidate {
  /** "media:<id>" or "work:<foreignId>". */
  key: string
  bookId?: number
  mediaId?: number
  foreignId: string
  title: string
  position?: string
  inLibrary: boolean
  coverUrl?: string
}

/** Exactly one of mediaId (library books) or foreignId (books to add). */
export interface ImportAssignment {
  path: string
  mediaType: MediaType
  mediaId?: number
  foreignId?: string
}

export interface ImportRequest {
  assignments: ImportAssignment[]
  skip: string[]
}

export interface ImportPreview {
  items: { path: string; destination: string; conflict?: string }[]
  /** Invalid assignments. */
  errors: string[]
}

const inFlight = (books: BookDTO[]) => books.some((b) => Object.values(b.media).some((m) => m.status === 'processing'))

export const useSeries = (foreignId: string) =>
  useSWR<SeriesDTO>(`series/${encodeURIComponent(foreignId)}`, {
    refreshInterval: (series) => (series && inFlight(series.books) ? 10_000 : 0),
  })

export const useLibrarySeries = (take: number, skip: number) =>
  useSWR<Page<SeriesDTO>>(`library/series?take=${take}&skip=${skip}`, { keepPreviousData: true })

/**
 * The books of a collection, aligned with parts; an entry is undefined when that
 * book failed to load. The string key lets revalidateAll refresh it.
 */
export const useCollectionBooks = (foreignId: string, parts: WorkRef[]) =>
  useSWR(`collection/${encodeURIComponent(foreignId)}`, async () => {
    const results = await Promise.allSettled(parts.map((p) => api.get<BookDTO>(`book/${encodeURIComponent(p.foreignId)}`)))
    return results.map((r) => (r.status === 'fulfilled' ? r.value : undefined))
  })
