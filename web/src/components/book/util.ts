import type { BookDTO, MediaStatus, MediaType } from '../../api/types'

export const bookPath = (foreignId: string) => `/book/${encodeURIComponent(foreignId)}`
export const seriesPath = (foreignId: string) => `/series/${encodeURIComponent(foreignId)}`
export const authorPath = (foreignId: string) => `/author/${encodeURIComponent(foreignId)}`

export const authorNames = (book: BookDTO) => (book.authors ?? []).map((a) => a.name).join(', ')

export const publishedYear = (book: BookDTO) => book.publishedDate?.slice(0, 4)

export const isRequestable = (status: MediaStatus) => status === 'unknown' || status === 'declined'

/** Media types worth a pill: tracked ones, plus what metadata says exists. */
export function relevantMedia(book: BookDTO): MediaType[] {
  const types: MediaType[] = []
  if (book.media.ebook.status !== 'unknown' || !book.id) types.push('ebook')
  if (book.media.audiobook.status !== 'unknown' || book.audiobook) types.push('audiobook')
  return types
}

/** The single status a card shows, best first. */
export function headlineStatus(book: BookDTO): 'available' | 'processing' | 'pending' | null {
  const statuses = [book.media.ebook.status, book.media.audiobook.status]
  return (['available', 'processing', 'pending'] as const).find((s) => statuses.includes(s)) ?? null
}
