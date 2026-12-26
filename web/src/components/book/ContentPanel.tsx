import { ArrowDownTrayIcon, PlusIcon } from '@heroicons/react/24/outline'
import { apiUrl } from '../../api/client'
import { MEDIA_LABELS, Permission, type BookDTO, type MediaFileDTO, type MediaType } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { MediaPill, StatusBadge } from '../ui/Badge'
import { Button, buttonClasses } from '../ui/Button'
import { ProgressBar } from '../ui/feedback'
import { formatBytes, formatDuration } from '../ui/format'
import { KindleConversion } from './KindleConversion'
import { isRequestable } from './util'

interface ContentPanelProps {
  book: BookDTO
  type: MediaType
  onRequest: (type: MediaType) => void
}

function facts(book: BookDTO, type: MediaType, files: MediaFileDTO[]): [string, string | number | undefined][] {
  const size = book.media[type].sizeOnDisk
  const shared: [string, string | undefined][] = [
    ['Format', [...new Set(files.map((f) => f.format.toUpperCase()))].join(', ')],
    ['Size', size ? formatBytes(size) : undefined],
  ]
  if (type === 'ebook') return [...shared, ['Pages', book.pageCount], ['Publisher', book.publisher]]
  const audio = book.audiobook
  return [
    ...shared,
    ['Narrated by', audio?.narrators?.join(', ')],
    ['Duration', audio?.durationSeconds ? formatDuration(audio.durationSeconds) : undefined],
    ['Edition', audio?.abridged ? 'Abridged' : undefined],
    ['Publisher', audio?.publisher],
    ['ASIN', audio?.asin],
  ]
}

export function ContentPanel({ book, type, onRequest }: ContentPanelProps) {
  const { can } = useAuth()
  const media = book.media[type]
  const files = media.files ?? []
  const canDownload = can(Permission.Download)
  const rows = facts(book, type, files).filter(([, value]) => value)

  return (
    <section aria-label={MEDIA_LABELS[type]} className="flex flex-col rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      <header className="flex items-center justify-between gap-2">
        <h2 className="flex items-center gap-2 text-lg font-bold text-white">
          {MEDIA_LABELS[type]}
          <MediaPill type={type} />
        </h2>
        <StatusBadge status={media.status} />
      </header>

      {rows.length > 0 && (
        <dl className="mt-4 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
          {rows.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-gray-500">{label}</dt>
              <dd className="min-w-0 break-words text-gray-300">{value}</dd>
            </div>
          ))}
        </dl>
      )}

      <div className="mt-auto pt-5">
        {media.status === 'available' ? (
          <>
            <ul className="max-h-64 divide-y divide-gray-700 overflow-y-auto rounded-lg border border-gray-700">
              {files.map((file) => (
                <li key={file.id} className="flex items-center gap-3 px-3 py-2">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm text-gray-200" title={file.relativePath}>
                      {file.name}
                    </p>
                    <p className="text-xs text-gray-500">
                      {file.format.toUpperCase()} · {formatBytes(file.size)}
                      {file.bitrateKbps ? ` · ${file.bitrateKbps} kbps` : ''}
                    </p>
                  </div>
                  {canDownload && (
                    <a href={apiUrl(`files/${file.id}/download`)} download aria-label={`Download ${file.name}`} className={buttonClasses('secondary', 'sm')}>
                      <ArrowDownTrayIcon />
                    </a>
                  )}
                </li>
              ))}
            </ul>
            {!canDownload && <p className="mt-2 text-xs text-gray-500">Your account doesn't have download access.</p>}
            {canDownload && files.length > 1 && book.id && (
              <a href={apiUrl(`library/${book.id}/media/${type}/download`)} download className={buttonClasses('primary', 'md', 'mt-3 w-full')}>
                <ArrowDownTrayIcon />
                Download all
              </a>
            )}
            {canDownload && media.kindle && book.id && <KindleConversion key={book.id} bookId={book.id} kindle={media.kindle} />}
          </>
        ) : media.status === 'pending' ? (
          <p className="text-sm text-yellow-300">Pending approval.</p>
        ) : media.status === 'processing' ? (
          media.downloadProgress != null ? (
            <>
              <p className="mb-2 text-sm text-indigo-300">Processing ({Math.round(media.downloadProgress * 100)}%)</p>
              <ProgressBar value={media.downloadProgress} />
            </>
          ) : (
            <p className="text-sm text-indigo-300">Processing: waiting for a release.</p>
          )
        ) : null}

        {isRequestable(media.status) &&
          (book.collection?.length ? (
            <p className="text-sm text-gray-500">Request the books in this edition individually.</p>
          ) : can(Permission.Request) ? (
            <Button className="w-full" onClick={() => onRequest(type)}>
              <PlusIcon />
              {media.status === 'declined' ? 'Request again' : 'Request'}
            </Button>
          ) : (
            <p className="text-sm text-gray-500">Not in the library.</p>
          ))}
      </div>
    </section>
  )
}
