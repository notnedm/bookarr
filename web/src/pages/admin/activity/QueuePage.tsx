import { ArrowDownTrayIcon, ArrowPathIcon, ExclamationCircleIcon, TrashIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { api } from '../../../api/client'
import { useQueue } from '../../../api/hooks'
import type { BookDTO, DownloadDTO, SeriesDTO } from '../../../api/types'
import { SourceLink } from '../../../components/admin/HistorySource'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { CoverImage } from '../../../components/book/CoverImage'
import { PackBooks } from '../../../components/book/PackBooks'
import { Badge, MediaPill, ProtocolPill, StatusBadge } from '../../../components/ui/Badge'
import { Button, buttonClasses } from '../../../components/ui/Button'
import { EmptyState, ProgressBar } from '../../../components/ui/feedback'
import { Checkbox } from '../../../components/ui/form'
import { formatBytes, formatDuration } from '../../../components/ui/format'
import { ConfirmDialog } from '../../../components/ui/Modal'

/**
 * The automatic searches that replace a download: the series search for a pack,
 * else one per book it covers.
 */
async function searchPaths({ bookId, books, mediaType }: DownloadDTO): Promise<string[]> {
  if (books) {
    const { seriesForeignId } = await api.get<BookDTO>(`library/${bookId}`)
    const series = seriesForeignId ? await api.get<SeriesDTO>(`series/${encodeURIComponent(seriesForeignId)}`) : undefined
    if (series?.id) return [`library/series/${series.id}/media/${mediaType}/search`]
  }
  return (books ?? [{ bookId }]).map((book) => `library/${book.bookId}/media/${mediaType}/search`)
}

export function QueuePage() {
  const { data, error } = useQueue()
  const [removing, setRemoving] = useState<DownloadDTO>()
  const [removeFromClient, setRemoveFromClient] = useState(true)
  const [blocklist, setBlocklist] = useState(false)
  const { busy, run } = useAction()

  function ask(download: DownloadDTO) {
    setRemoveFromClient(true)
    setBlocklist(false)
    setRemoving(download)
  }

  // The release of a failed download is already blocklisted, so the search picks another.
  function retry(download: DownloadDTO) {
    void run(
      `retry-${download.id}`,
      async () => {
        // Looked up first: a failure here must leave the row to retry from.
        const paths = await searchPaths(download)
        await api.del(`queue/${download.id}`)
        await Promise.all(paths.map((path) => api.post(path)))
      },
      `Searching again for "${download.bookTitle}"`,
    )
  }

  async function remove() {
    if (!removing) return
    const query = new URLSearchParams()
    if (removeFromClient) query.set('removeFromClient', '1')
    if (blocklist) query.set('blocklist', '1')
    if (await run('remove', () => api.del(`queue/${removing.id}?${query}`), 'Removed from queue')) setRemoving(undefined)
  }

  return (
    <Loadable data={data} error={error}>
      {(queue) => (
        <>
          {queue.length === 0 ? (
            <EmptyState icon={ArrowDownTrayIcon} title="Queue is empty" description="Active downloads show up here." />
          ) : (
            <ul className="space-y-3">
              {queue.map((download) => {
                // While queued, an IRC download's "error" is the bot's latest message.
                const note = download.status === 'queued' && download.protocol === 'irc'
                return (
                  <li key={download.id} className="flex gap-4 rounded-xl bg-gray-800 p-4 ring-1 ring-gray-700">
                    <div className="aspect-[2/3] w-14 shrink-0 self-start overflow-hidden rounded-md">
                      <CoverImage src={download.coverUrl} title={download.bookTitle} />
                    </div>
                    <div className="min-w-0 flex-1 space-y-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <Link to={`/library/book/${download.bookId}`} className="min-w-0 truncate font-bold text-white hover:underline">
                          {download.bookTitle}
                        </Link>
                        <MediaPill type={download.mediaType} />
                        <ProtocolPill protocol={download.protocol} />
                        <StatusBadge status={download.status} />
                        {download.books && <Badge color="purple">{download.books.length} books</Badge>}
                        {download.error && !note && (
                          <span title={download.error} aria-label={download.error}>
                            <ExclamationCircleIcon className="size-5 text-red-400" />
                          </span>
                        )}
                      </div>
                      <p className="text-sm break-all text-gray-400">
                        <SourceLink title={download.title} url={download.infoUrl} />
                      </p>
                      {download.books && (
                        <div className="flex flex-wrap gap-1">
                          <PackBooks books={download.books} />
                        </div>
                      )}
                      <ProgressBar value={download.progress} />
                      <p className="text-xs text-gray-500">
                        {Math.round(download.progress * 100)}% of {formatBytes(download.size)}
                        {download.etaSeconds ? ` · ${formatDuration(download.etaSeconds)} left` : ''}
                        {' · '}
                        {download.downloadClient}
                        {download.indexer && ` · ${download.indexer}`}
                      </p>
                      {download.error && <p className={`text-xs break-words ${note ? 'text-gray-400' : 'text-red-300'}`}>{download.error}</p>}
                      {(download.status === 'importBlocked' || (download.status === 'completed' && download.books)) && (
                        <Link to={`/activity/queue/${download.id}/import`} className={buttonClasses('secondary', 'sm', 'border-amber-500! bg-amber-500! text-gray-900! hover:bg-amber-400!')}>
                          Review import
                        </Link>
                      )}
                    </div>
                    {download.status === 'failed' && (
                      <Button size="sm" className="self-start" loading={busy === `retry-${download.id}`} disabled={!!busy} onClick={() => retry(download)}>
                        <ArrowPathIcon />
                        Retry
                      </Button>
                    )}
                    <Button variant="ghost" size="sm" className="self-start" aria-label={`Remove ${download.title}`} onClick={() => ask(download)}>
                      <TrashIcon />
                    </Button>
                  </li>
                )
              })}
            </ul>
          )}
          <ConfirmDialog
            open={!!removing}
            title="Remove from queue"
            confirmLabel="Remove"
            loading={busy === 'remove'}
            onClose={() => setRemoving(undefined)}
            onConfirm={() => void remove()}
            message={
              <div className="space-y-3">
                <p className="break-all">{removing?.title}</p>
                <Checkbox label="Remove from download client" description="Also deletes the downloaded data." checked={removeFromClient} onChange={(e) => setRemoveFromClient(e.target.checked)} />
                <Checkbox label="Blocklist release" description="Never grab this release again." checked={blocklist} onChange={(e) => setBlocklist(e.target.checked)} />
              </div>
            }
          />
        </>
      )}
    </Loadable>
  )
}
