import { CheckCircleIcon } from '@heroicons/react/24/outline'
import { useEffect } from 'react'
import { mutate } from 'swr'
import { api } from '../../api/client'
import { useLiveConnected } from '../../api/live'
import { isActiveConversion, keysStartingWith, useConversions } from '../../api/liveHooks'
import type { KindleInfo } from '../../api/types'
import { useAction } from '../admin/useAction'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { ProgressBar, Spinner } from '../ui/feedback'

const FALLBACK_POLL_MS = 15_000

/** Kindle-over-USB state of an ebook, with the calibre conversion action when no existing file works. */
export function KindleConversion({ bookId, kindle }: { bookId: number; kindle: KindleInfo }) {
  const { busy, run } = useAction()
  const connected = useLiveConnected()
  const { data: conversions } = useConversions()
  const { compatible, convertible, converting } = kindle
  const format = kindle.format.toUpperCase()

  // The live job is newer than the book response it belongs to.
  const job =
    conversions?.find((c) => c.bookId === bookId && isActiveConversion(c)) ?? conversions?.find((c) => c.id === kindle.conversionId)
  const active = job ? isActiveConversion(job) : converting

  // Without events for this job (stream down, or another user's job) the book has to be polled.
  const poll = converting && (!connected || !job || !isActiveConversion(job))
  useEffect(() => {
    if (!poll) return
    const timer = window.setInterval(() => void mutate(keysStartingWith('book/')), FALLBACK_POLL_MS)
    return () => window.clearInterval(timer)
  }, [poll])

  if (active) {
    if ((job?.status ?? (kindle.queuePosition ? 'queued' : 'running')) === 'queued') {
      const position = job ? job.queuePosition : kindle.queuePosition
      return (
        <div className="mt-3 flex items-center justify-between gap-2">
          <p role="status" className="text-sm text-indigo-300">
            Queued for conversion{position ? ` — #${position} in line` : ''}
          </p>
          {job && (
            <Button variant="ghost" size="sm" loading={!!busy} onClick={() => void run('cancel', () => api.del(`conversions/${job.id}`), 'Conversion cancelled')}>
              Cancel
            </Button>
          )}
        </div>
      )
    }
    const progress = job?.progress ?? kindle.progress ?? 0
    return (
      <div className="mt-3 space-y-2">
        <p role="status" className="flex items-center gap-2 text-sm text-indigo-300">
          <Spinner className="size-4" />
          Converting for Kindle… {Math.round(progress * 100)}%
        </p>
        <ProgressBar value={progress} />
      </div>
    )
  }

  if (compatible || job?.status === 'completed')
    return (
      <Badge className="mt-3 bg-green-500/10! text-green-300! ring-1 ring-green-500/30">
        <CheckCircleIcon className="size-4" />
        Kindle USB ready
      </Badge>
    )

  if (!convertible) return null

  const error = job?.status === 'failed' ? job.error : kindle.error
  return (
    <div className="mt-3 space-y-2">
      {error && (
        <p role="alert" className="text-xs break-words text-red-300">
          {error}
        </p>
      )}
      <Button
        variant="secondary"
        className="w-full"
        loading={!!busy}
        onClick={() => void run('convert', () => api.post(`library/${bookId}/media/ebook/convert`), 'Conversion queued')}
      >
        {error ? 'Retry' : `Convert for Kindle (${format})`}
      </Button>
      <p className="text-xs text-gray-500">None of the files can be copied to a Kindle over USB. Bookarr will create a {format} copy with calibre.</p>
    </div>
  )
}
