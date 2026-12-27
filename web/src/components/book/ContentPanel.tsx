import { ArrowDownTrayIcon, EyeIcon, PlayIcon, PlusIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { apiUrl } from '../../api/client'
import { MEDIA_LABELS, Permission, type BookDTO, type MediaFileDTO, type MediaType } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { Badge, MediaPill, StatusBadge } from '../ui/Badge'
import { Button, buttonClasses } from '../ui/Button'
import { ProgressBar } from '../ui/feedback'
import { formatBytes, formatDuration } from '../ui/format'
import { KindleConversion } from './KindleConversion'
import { PreviewModal } from './PreviewModal'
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

/** Formats a Kindle reads over USB, best first (model.KindleUSBFormats). */
const KINDLE_USB_FORMATS = ['azw3', 'azw', 'mobi', 'kfx', 'prc', 'pdf', 'txt']

/** What previewing a row shows: itself, or the EPUB twin of a Kindle file. */
function previewSource(file: MediaFileDTO, files: MediaFileDTO[]): MediaFileDTO | undefined {
  if (file.format === 'epub' || file.format === 'pdf') return file
  if (file.format === 'azw3' || file.format === 'mobi') return files.find((f) => f.format === 'epub')
}

export function ContentPanel({ book, type, onRequest }: ContentPanelProps) {
  const { can } = useAuth()
  const media = book.media[type]
  const files = media.files ?? []
  const canDownload = can(Permission.Download)
  const rows = facts(book, type, files).filter(([, value]) => value)
  const [preview, setPreview] = useState<{ source: MediaFileDTO; file: MediaFileDTO }>()
  const kindleFormat = type === 'ebook' ? KINDLE_USB_FORMATS.find((format) => files.some((f) => f.format === format)) : undefined
  const kindleBest = files.find((f) => f.format === kindleFormat)

  return (
    <section aria-label={MEDIA_LABELS[type]} className="flex min-w-0 flex-col rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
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
            {type === 'audiobook' && canDownload && media.mediaId && (
              <Link to={`/listen/${media.mediaId}`} className={buttonClasses('primary', 'md', 'mb-3 w-full')}>
                <PlayIcon />
                Listen
              </Link>
            )}
            <ul className="max-h-64 divide-y divide-gray-700 overflow-y-auto rounded-lg border border-gray-700">
              {files.map((file) => {
                const source = canDownload ? previewSource(file, files) : undefined
                return (
                  <li key={file.id} className="flex items-center gap-3 px-3 py-2">
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-sm text-gray-200" title={file.relativePath}>
                        {file.name}
                      </p>
                      <p className="text-xs text-gray-500">
                        {file.format.toUpperCase()} · {formatBytes(file.size)}
                        {file.bitrateKbps ? ` · ${file.bitrateKbps} kbps` : ''}
                      </p>
                      {file === kindleBest && (
                        <span title="Copy this file to your Kindle's documents folder over USB">
                          <Badge color="green">Best for Kindle</Badge>
                        </span>
                      )}
                    </div>
                    {source && (
                      <Button variant="secondary" size="sm" aria-label={`Preview ${file.name}`} title="Preview" onClick={() => setPreview({ source, file })}>
                        <EyeIcon />
                      </Button>
                    )}
                    {canDownload && (
                      <a href={apiUrl(`files/${file.id}/download`)} download aria-label={`Download ${file.name}`} className={buttonClasses('secondary', 'sm')}>
                        <ArrowDownTrayIcon />
                      </a>
                    )}
                  </li>
                )
              })}
            </ul>
            {preview && <PreviewModal {...preview} onClose={() => setPreview(undefined)} />}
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
