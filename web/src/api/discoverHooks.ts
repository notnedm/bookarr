import useSWR from 'swr'
import type { AuthorRef } from './types'

/** A curated series or author collection (GET discover/series). */
export interface CuratedSeries {
  kind: 'series' | 'author'
  foreignId: string
  name: string
  authors: AuthorRef[]
  coverUrl?: string
  bookCount: number
}

export const useCuratedSeries = () => useSWR<{ results: CuratedSeries[] }>('discover/series')
