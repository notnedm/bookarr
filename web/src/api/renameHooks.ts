import useSWR from 'swr'
import { api } from './client'
import type { MediaType } from './types'

/** A file whose path differs from the naming templates; paths are relative to the root folder. */
export interface RenameItem {
  fileId: number
  mediaType: MediaType
  from: string
  to: string
}

interface RenameList {
  files: RenameItem[]
}

/** What renaming the book's files would move; fetched while enabled. */
export const useRenamePlan = (bookId: number, enabled: boolean) => useSWR<RenameList>(enabled ? `library/${bookId}/rename` : null)

export const renameFiles = (bookId: number) => api.post<RenameList>(`library/${bookId}/rename`)
