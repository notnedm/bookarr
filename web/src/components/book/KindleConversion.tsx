import { CheckCircleIcon } from '@heroicons/react/24/outline'
import { useEffect, useRef } from 'react'
import { api } from '../../api/client'
import type { KindleInfo } from '../../api/types'
import { useAction } from '../admin/useAction'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Spinner } from '../ui/feedback'
import { useToast } from '../ui/Toast'

/** Kindle-over-USB state of an ebook, with the calibre conversion action when no existing file works. */
export function KindleConversion({ bookId, kindle }: { bookId: number; kindle: KindleInfo }) {
  const { busy, run } = useAction()
  const toast = useToast()
  const { compatible, convertible, converting, error } = kindle
  const format = kindle.format.toUpperCase()
  // Set while a conversion is in flight, so its success is announced once.
  const watching = useRef(false)

  useEffect(() => {
    if (converting) watching.current = true
    else if (watching.current && (compatible || error)) {
      watching.current = false
      if (compatible) toast.success('Kindle copy ready')
    }
  }, [converting, compatible, error, toast])

  if (converting)
    return (
      <p role="status" className="mt-3 flex items-center gap-2 text-sm text-indigo-300">
        <Spinner className="size-4" />
        Converting for Kindle…
      </p>
    )

  if (compatible)
    return (
      <Badge className="mt-3 bg-green-500/10! text-green-300! ring-1 ring-green-500/30">
        <CheckCircleIcon className="size-4" />
        Kindle USB ready
      </Badge>
    )

  if (!convertible) return null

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
        onClick={() =>
          void run(
            'convert',
            async () => {
              await api.post(`library/${bookId}/media/ebook/convert`)
              // A short conversion can finish before `converting` is ever observed.
              watching.current = true
            },
            'Conversion started',
          )
        }
      >
        {error ? 'Retry' : `Convert for Kindle (${format})`}
      </Button>
      <p className="text-xs text-gray-500">None of the files can be copied to a Kindle over USB. Bookarr will create a {format} copy with calibre.</p>
    </div>
  )
}
