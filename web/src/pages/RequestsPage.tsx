import { useSearchParams } from 'react-router'
import { Permission } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { PageHeader } from '../components/layout/PageHeader'
import { PrioritisedRequestList, RequestList } from '../components/requests/RequestList'
import { Select } from '../components/ui/form'

const FILTERS = [
  ['all', 'All requests'],
  ['needs-action', 'Needs action'],
  ['pending', 'Pending'],
  ['approved', 'Approved'],
  ['available', 'Available'],
  ['declined', 'Declined'],
  ['failed', 'Failed'],
]

export function RequestsPage() {
  const manager = useAuth().can(Permission.ManageRequests)
  const [params, setParams] = useSearchParams()
  const filter = params.get('filter') ?? 'all'
  const page = Math.max(1, Number(params.get('page')) || 1)
  const onPageChange = (next: number) => setParams({ filter, page: String(next) })

  return (
    <>
      <PageHeader title="Requests">
        <Select aria-label="Filter" value={filter} onChange={(e) => setParams({ filter: e.target.value }, { replace: true })}>
          {FILTERS.filter(([value]) => manager || value !== 'needs-action').map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
      </PageHeader>
      {manager && filter === 'all' ? (
        <PrioritisedRequestList page={page} onPageChange={onPageChange} />
      ) : (
        <RequestList filter={filter} page={page} onPageChange={onPageChange} />
      )}
    </>
  )
}
