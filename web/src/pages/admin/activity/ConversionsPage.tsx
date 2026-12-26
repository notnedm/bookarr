import { ArrowPathIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import { api } from '../../../api/client'
import { useConversions } from '../../../api/liveHooks'
import type { ConversionStatus } from '../../../api/types'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { Badge, type BadgeColor } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState, ProgressBar } from '../../../components/ui/feedback'
import { formatRelativeTime } from '../../../components/ui/format'
import { Table, TBody, Td, Th, THead, Tr } from '../../../components/ui/Table'

const STATUSES: Record<ConversionStatus, [string, BadgeColor]> = {
  queued: ['Queued', 'gray'],
  running: ['Converting', 'indigo'],
  completed: ['Completed', 'green'],
  failed: ['Failed', 'red'],
}

export function ConversionsPage() {
  const { data, error } = useConversions()
  const { busy, run } = useAction()

  return (
    <Loadable data={data} error={error}>
      {(conversions) =>
        conversions.length === 0 ? (
          <EmptyState icon={ArrowPathIcon} title="No conversions" description="Kindle conversions show up here." />
        ) : (
          <Table>
            <THead>
              <Tr>
                <Th>Book</Th>
                <Th>Status</Th>
                <Th>Position</Th>
                <Th>Progress</Th>
                <Th>Requested by</Th>
                <Th>Error</Th>
                <Th />
              </Tr>
            </THead>
            <TBody>
              {conversions.map((conversion) => {
                const [label, color] = STATUSES[conversion.status]
                const percent = Math.round(conversion.progress * 100)
                return (
                  <Tr key={conversion.id}>
                    <Td className="min-w-48">
                      <Link to={`/library/book/${conversion.bookId}`} className="font-medium text-white hover:underline">
                        {conversion.bookTitle}
                      </Link>
                      <p className="text-xs text-gray-500">
                        {conversion.format.toUpperCase()} · {formatRelativeTime(conversion.finishedAt ?? conversion.createdAt)}
                      </p>
                    </Td>
                    <Td>
                      <Badge color={color}>{label}</Badge>
                    </Td>
                    <Td>{conversion.status === 'queued' && conversion.queuePosition ? `#${conversion.queuePosition}` : '—'}</Td>
                    <Td className="min-w-32">
                      {conversion.status === 'running' ? (
                        <>
                          <ProgressBar value={conversion.progress} />
                          <p className="mt-1 text-xs text-gray-500">{percent}%</p>
                        </>
                      ) : (
                        '—'
                      )}
                    </Td>
                    <Td>{conversion.requestedBy?.username ?? '—'}</Td>
                    <Td className="min-w-40 break-words text-red-300!">{conversion.error}</Td>
                    <Td>
                      {conversion.status === 'queued' && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={`Cancel conversion of ${conversion.bookTitle}`}
                          loading={busy === String(conversion.id)}
                          disabled={!!busy}
                          onClick={() => void run(String(conversion.id), () => api.del(`conversions/${conversion.id}`), 'Conversion cancelled')}
                        >
                          <XMarkIcon />
                        </Button>
                      )}
                    </Td>
                  </Tr>
                )
              })}
            </TBody>
          </Table>
        )
      }
    </Loadable>
  )
}
