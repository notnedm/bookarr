import { ClockIcon } from '@heroicons/react/24/outline'
import { Link, useSearchParams } from 'react-router'
import useSWR from 'swr'
import type { HistoryDTO, Page } from '../../../api/types'
import { EventBadge, HISTORY_EVENTS } from '../../../components/admin/EventBadge'
import { HistorySource } from '../../../components/admin/HistorySource'
import { Loadable } from '../../../components/admin/Loadable'
import { Pager } from '../../../components/admin/Pager'
import { MediaPill } from '../../../components/ui/Badge'
import { EmptyState } from '../../../components/ui/feedback'
import { Select } from '../../../components/ui/form'
import { formatRelativeTime } from '../../../components/ui/format'
import { Table, TBody, Td, Th, THead, Tr } from '../../../components/ui/Table'

const PAGE_SIZE = 25

export function HistoryPage() {
  const [params, setParams] = useSearchParams()
  const event = params.get('event') ?? ''
  const page = Math.max(1, Number(params.get('page')) || 1)
  const query = new URLSearchParams({ take: String(PAGE_SIZE), skip: String((page - 1) * PAGE_SIZE) })
  if (event) query.set('event', event)
  const { data, error } = useSWR<Page<HistoryDTO>>(`history?${query}`, { keepPreviousData: true })

  function go(nextEvent: string, nextPage: number) {
    const next = new URLSearchParams()
    if (nextEvent) next.set('event', nextEvent)
    if (nextPage > 1) next.set('page', String(nextPage))
    setParams(next, { replace: true })
  }

  return (
    <>
      <div className="mb-4 flex justify-end">
        <Select aria-label="Filter by event" value={event} onChange={(e) => go(e.target.value, 1)}>
          <option value="">All events</option>
          {HISTORY_EVENTS.map(({ value, label }) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
      </div>
      <Loadable data={data} error={error}>
        {({ results, total }) => (
          <>
            {results.length === 0 ? (
              <EmptyState icon={ClockIcon} title="No history" />
            ) : (
              <Table>
                <THead>
                  <Tr>
                    <Th>Event</Th>
                    <Th>Book</Th>
                    <Th>Source</Th>
                    <Th>User</Th>
                    <Th>Date</Th>
                  </Tr>
                </THead>
                <TBody>
                  {results.map((item) => (
                    <Tr key={item.id}>
                      <Td>
                        <EventBadge event={item.event} />
                      </Td>
                      <Td className="min-w-48">
                        {item.bookId && item.event !== 'bookDeleted' ? (
                          <Link to={`/library/book/${item.bookId}`} className="font-medium text-white hover:underline">
                            {item.bookTitle || `Book ${item.bookId}`}
                          </Link>
                        ) : (
                          item.bookTitle || '—'
                        )}{' '}
                        {item.mediaType && <MediaPill type={item.mediaType} />}
                      </Td>
                      <Td className="max-w-md min-w-48 break-all">
                        <div title={item.data && Object.entries(item.data).map(([k, v]) => `${k}: ${String(v)}`).join('\n')}>
                          <HistorySource item={item} />
                        </div>
                      </Td>
                      <Td>{item.user?.username ?? '—'}</Td>
                      <Td className="whitespace-nowrap">
                        <time title={new Date(item.createdAt).toLocaleString()}>{formatRelativeTime(item.createdAt)}</time>
                      </Td>
                    </Tr>
                  ))}
                </TBody>
              </Table>
            )}
            <Pager page={page} pageSize={PAGE_SIZE} total={total} onChange={(next) => go(event, next)} />
          </>
        )}
      </Loadable>
    </>
  )
}
