import { useCallback, useMemo } from 'react'
import useSWR, { mutate } from 'swr'
import useSWRInfinite from 'swr/infinite'
import type {
  AuthMethod,
  AuthorDetail,
  BookDTO,
  DownloadClient,
  DownloadDTO,
  Indexer,
  JobStatus,
  Page,
  ProwlarrIndexer,
  ProwlarrSettings,
  QualityProfile,
  RequestCounts,
  RequestDTO,
  RootFolder,
  StatusResponse,
} from './types'

/** Revalidates every mounted query after a mutation (the signed-in user is unaffected). */
export const revalidateAll = () => mutate((key) => typeof key === 'string' && key !== 'auth/me')

export const useStatus = () => useSWR<StatusResponse>('status')

/** Whether the sign-in method is enabled; false until the status has loaded. */
export const useAuthMethodEnabled = (method: AuthMethod) => useStatus().data?.auth.methods.includes(method) ?? false

export const useBook = (foreignId: string) =>
  useSWR<BookDTO>(`book/${encodeURIComponent(foreignId)}`, {
    // Keep conversion state and download progress fresh while something is in flight.
    refreshInterval: (book) => {
      if (!book) return 0
      const media = Object.values(book.media)
      if (media.some((m) => m.kindle?.converting)) return 3000
      return media.some((m) => m.status === 'processing') ? 10_000 : 0
    },
  })

export const useAuthor = (foreignId: string) => useSWR<AuthorDetail>(`author/${encodeURIComponent(foreignId)}`)

export const useBooks = (path: string) => useSWR<Page<BookDTO>>(path)

export const useRequests = (params: { filter?: string; mine?: boolean; take: number; skip?: number }) => {
  const query = new URLSearchParams({
    filter: params.filter ?? 'all',
    take: String(params.take),
    skip: String(params.skip ?? 0),
  })
  if (params.mine) query.set('mine', '1')
  return useSWR<Page<RequestDTO>>(`requests?${query}`, { keepPreviousData: true })
}

export const useRequestCount = (enabled: boolean) =>
  useSWR<RequestCounts>(enabled ? 'requests/count' : null, { refreshInterval: 60_000 })

/**
 * "Load more" pagination. keyFor maps a zero-based page index to an API path,
 * or null to disable fetching.
 */
export function useInfiniteBooks(keyFor: (index: number) => string | null) {
  const { data, error, isLoading, size, setSize } = useSWRInfinite<Page<BookDTO>>(
    (index, previous: Page<BookDTO> | null) => (previous && previous.results.length === 0 ? null : keyFor(index)),
  )
  const books = useMemo(() => {
    // External providers can repeat a work across pages.
    const seen = new Map<string, BookDTO>()
    for (const page of data ?? []) for (const book of page.results) seen.set(book.foreignId, book)
    return [...seen.values()]
  }, [data])

  const last = data?.[data.length - 1]
  const fetched = data?.reduce((sum, page) => sum + page.results.length, 0) ?? 0
  const loadMore = useCallback(() => void setSize((n) => n + 1), [setSize])

  return {
    books,
    error: error as Error | undefined,
    isLoading,
    isLoadingMore: !error && size > 1 && data !== undefined && data[size - 1] === undefined,
    hasMore: !!last && last.results.length > 0 && fetched < last.total,
    loadMore,
  }
}

/** Download queue, polled while mounted. */
export const useQueue = () => useSWR<DownloadDTO[]>('queue', { refreshInterval: 5000 })

export const useJobs = () => useSWR<JobStatus[]>('settings/jobs', { refreshInterval: 5000 })

export const useRootFolders = (enabled = true) => useSWR<RootFolder[]>(enabled ? 'settings/root-folders' : null)

export const useQualityProfiles = (enabled = true) => useSWR<QualityProfile[]>(enabled ? 'settings/quality-profiles' : null)

export const useIndexers = (enabled = true) => useSWR<Indexer[]>(enabled ? 'settings/indexers' : null)

export const useDownloadClients = (enabled = true) => useSWR<DownloadClient[]>(enabled ? 'settings/download-clients' : null)

export const useProwlarrSettings = () => useSWR<ProwlarrSettings>('settings/prowlarr')

/** Prowlarr's indexers. While automatic sync has eligible ones left to import, polls until they appear. */
export const useProwlarrIndexers = (enabled: boolean, syncEnabled: boolean) =>
  useSWR<ProwlarrIndexer[]>(enabled ? 'settings/prowlarr/indexers' : null, {
    refreshInterval: (indexers) => (syncEnabled && indexers?.some((i) => i.eligible && !i.bookarrIndexerId) ? 5000 : 0),
  })
