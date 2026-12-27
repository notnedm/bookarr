import { NoSymbolIcon, TrashIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import useSWR from 'swr'
import { api } from '../../../api/client'
import type { BlocklistItem } from '../../../api/types'
import { SourceLink } from '../../../components/admin/HistorySource'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { MediaPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState } from '../../../components/ui/feedback'
import { formatDate } from '../../../components/ui/format'
import { Table, TBody, Td, Th, THead, Tr } from '../../../components/ui/Table'

export function BlocklistPage() {
  const { data, error } = useSWR<BlocklistItem[]>('blocklist')
  const { busy, run } = useAction()

  return (
    <Loadable data={data} error={error}>
      {(items) =>
        items.length === 0 ? (
          <EmptyState icon={NoSymbolIcon} title="Blocklist is empty" description="Failed or rejected releases are listed here." />
        ) : (
          <Table>
            <THead>
              <Tr>
                <Th>Book</Th>
                <Th>Release</Th>
                <Th>Indexer</Th>
                <Th>Reason</Th>
                <Th>Date</Th>
                <Th />
              </Tr>
            </THead>
            <TBody>
              {items.map((item) => (
                <Tr key={item.id}>
                  <Td className="min-w-48">
                    {item.bookTitle ? (
                      <Link to={`/library/book/${item.bookId}`} className="font-medium text-white hover:underline">
                        {item.bookTitle}
                      </Link>
                    ) : (
                      '—'
                    )}{' '}
                    {item.mediaType && <MediaPill type={item.mediaType} />}
                  </Td>
                  <Td className="min-w-64 break-all text-white">
                    <SourceLink title={item.sourceTitle} url={item.infoUrl} />
                  </Td>
                  <Td>{item.indexer}</Td>
                  <Td className="min-w-40">{item.reason}</Td>
                  <Td className="whitespace-nowrap">{formatDate(item.createdAt)}</Td>
                  <Td>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove ${item.sourceTitle} from blocklist`}
                      loading={busy === String(item.id)}
                      disabled={!!busy}
                      onClick={() => void run(String(item.id), () => api.del(`blocklist/${item.id}`), 'Removed from blocklist')}
                    >
                      <TrashIcon />
                    </Button>
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        )
      }
    </Loadable>
  )
}
