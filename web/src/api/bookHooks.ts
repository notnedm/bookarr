import { api, apiUrl } from './client'
import type { SeriesDTO } from './types'

/** A place in an EPUB; href is relative to preview/{token}/res/ and may carry a fragment. */
export interface PreviewEntry {
  href: string
  title: string
  /** TOC nesting, absent at the top level. */
  level?: number
}

/** POST files/{id}/preview. */
export interface PreviewDTO {
  /** Authorises the preview resources for an hour, without a cookie. */
  token: string
  kind: 'epub' | 'pdf'
  title: string
  spine?: PreviewEntry[]
  toc?: PreviewEntry[]
}

export const createPreview = (fileId: number) => api.post<PreviewDTO>(`files/${fileId}/preview`)

export const previewUrl = (token: string, path: string) => apiUrl(`preview/${token}/${path}`)

/** Leaves books out of a series, or takes them back in. */
export const setSeriesExclusions = (seriesId: string, foreignIds: string[], excluded: boolean) =>
  api.put<SeriesDTO>(`series/${encodeURIComponent(seriesId)}/exclusions`, { foreignIds, excluded })
