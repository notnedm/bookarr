import { ExclamationTriangleIcon, MagnifyingGlassIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import useSWR from 'swr'
import { api, ApiError, errorMessage } from '../../api/client'
import { MEDIA_LABELS, type MediaType, type ReleaseDTO } from '../../api/types'
import { PackBooks } from '../book/PackBooks'
import { Badge, ProtocolPill } from '../ui/Badge'
import { Button } from '../ui/Button'
import { EmptyState, Spinner } from '../ui/feedback'
import { formatBytes, formatRelativeTime, languageName } from '../ui/format'
import { ConfirmDialog, Modal } from '../ui/Modal'
import { Table, TBody, Td, Th, THead, Tr } from '../ui/Table'
import { useAction } from './useAction'

interface ReleasesModalProps {
  /** API path of a book's or series' media, which has /releases and /grab below it. */
  path: string
  type: MediaType
  open: boolean
  onClose: () => void
}

/** Interactive search. */
export function ReleasesModal({ open, onClose, ...props }: ReleasesModalProps) {
  return (
    <Modal open={open} onClose={onClose} title={`${MEDIA_LABELS[props.type]} releases`} size="xl">
      <Releases path={props.path} onClose={onClose} />
    </Modal>
  )
}

function Releases({ path, onClose }: Pick<ReleasesModalProps, 'path' | 'onClose'>) {
  // An array key keeps revalidateAll from repeating this slow indexer search.
  const { data, error, isValidating, mutate } = useSWR(['releases', path], () => api.get<ReleaseDTO[]>(`${path}/releases`), {
    revalidateOnFocus: false,
    revalidateOnReconnect: false,
    shouldRetryOnError: false,
  })
  const { busy, run } = useAction()
  const [rejected, setRejected] = useState<ReleaseDTO>()
  const [expired, setExpired] = useState<string>()

  async function grab({ guid, indexerId }: ReleaseDTO) {
    const send = () =>
      api.post(`${path}/grab`, { guid, indexerId }).catch((e: unknown) => {
        if (e instanceof ApiError && e.status === 410) setExpired(e.message)
        throw e
      })
    if (await run(guid, send, 'Release sent to download client')) onClose()
    setRejected(undefined)
  }

  function searchAgain() {
    setExpired(undefined)
    void mutate()
  }

  if (isValidating) {
    return (
      <div className="flex flex-col items-center gap-3 py-12 text-gray-400">
        <Spinner className="size-8" />
        Searching indexers…
      </div>
    )
  }
  if (expired) {
    return <EmptyState icon={ExclamationTriangleIcon} title={expired} action={<Button onClick={searchAgain}>Search again</Button>} />
  }
  if (error || !data) {
    return (
      <EmptyState icon={ExclamationTriangleIcon} title="Search failed" description={errorMessage(error)} action={<Button onClick={() => void mutate()}>Try again</Button>} />
    )
  }
  if (data.length === 0) return <EmptyState icon={MagnifyingGlassIcon} title="No releases found" />

  return (
    <>
      <div className="max-h-[70vh] overflow-y-auto">
        <Table>
          <THead>
            <Tr>
              <Th>Title</Th>
              <Th>Indexer</Th>
              <Th>Size</Th>
              <Th>Seeders</Th>
              <Th>Format</Th>
              <Th>Bitrate</Th>
              <Th>Languages</Th>
              <Th>Score</Th>
              <Th />
            </Tr>
          </THead>
          <TBody>
            {data.map((release) => {
              const rejections = release.rejections ?? []
              const dim = release.accepted ? '' : 'opacity-50'
              return (
                <Tr key={`${release.indexerId}/${release.guid}`}>
                  <Td className={`min-w-64 break-all ${dim}`}>
                    {release.infoUrl ? (
                      <a href={release.infoUrl} target="_blank" rel="noreferrer" className="text-white hover:underline">
                        {release.title}
                      </a>
                    ) : (
                      <span className="text-white">{release.title}</span>
                    )}
                    <div className="mt-1 flex flex-wrap items-center gap-2">
                      <ProtocolPill protocol={release.protocol} />
                      {release.isPack && <Badge color="purple">Pack</Badge>}
                      {release.books && <PackBooks books={release.books} />}
                      {/* Usenet has no seeders; age is what tells releases apart. A year-1 date means unknown. */}
                      {release.protocol === 'usenet' && !release.publishDate.startsWith('0001') && (
                        <span className="text-xs text-gray-400">Posted {formatRelativeTime(release.publishDate)}</span>
                      )}
                    </div>
                  </Td>
                  <Td className={dim}>
                    {release.indexer}
                    {release.bot && <span className="text-gray-400"> · {release.bot}</span>}
                  </Td>
                  <Td className={`whitespace-nowrap ${dim}`}>{formatBytes(release.size)}</Td>
                  <Td className={dim}>{release.protocol === 'torrent' ? release.seeders : '—'}</Td>
                  <Td className={dim}>{release.format?.toUpperCase() || '—'}</Td>
                  <Td className={`whitespace-nowrap ${dim}`}>{release.bitrateKbps ? `${release.bitrateKbps} kbps` : '—'}</Td>
                  <Td className={dim}>{release.languages?.map(languageName).join(', ') || '—'}</Td>
                  <Td className={dim}>{release.score}</Td>
                  <Td>
                    <div className="flex items-center justify-end gap-2">
                      {!release.accepted && (
                        <span title={rejections.join('\n')} aria-label={`Rejected: ${rejections.join(', ')}`}>
                          <ExclamationTriangleIcon className="size-5 text-yellow-400" />
                        </span>
                      )}
                      <Button
                        size="sm"
                        variant={release.accepted ? 'primary' : 'secondary'}
                        loading={busy === release.guid}
                        disabled={!!busy}
                        onClick={() => (release.accepted ? void grab(release) : setRejected(release))}
                      >
                        Grab
                      </Button>
                    </div>
                  </Td>
                </Tr>
              )
            })}
          </TBody>
        </Table>
      </div>
      <ConfirmDialog
        open={!!rejected}
        title="Grab rejected release?"
        confirmLabel="Grab anyway"
        loading={!!busy}
        onClose={() => setRejected(undefined)}
        onConfirm={() => rejected && void grab(rejected)}
        message={
          <>
            <p className="break-all">{rejected?.title}</p>
            <ul className="mt-2 list-disc pl-5">
              {rejected?.rejections?.map((reason) => (
                <li key={reason}>{reason}</li>
              ))}
            </ul>
          </>
        }
      />
    </>
  )
}
