import { useSearchParams } from 'react-router'
import { PageHeader } from '../components/layout/PageHeader'
import { RequestList } from '../components/requests/RequestList'
import { Select } from '../components/ui/form'

const FILTERS = [
  ['all', 'All requests'],
  ['pending', 'Pending'],
  ['approved', 'Approved'],
  ['available', 'Available'],
  ['declined', 'Declined'],
  ['failed', 'Failed'],
]

export function RequestsPage() {
  const [params, setParams] = useSearchParams()
  const filter = params.get('filter') ?? 'all'
  const page = Math.max(1, Number(params.get('page')) || 1)

  return (
    <>
      <PageHeader title="Requests">
        <Select aria-label="Filter" value={filter} onChange={(e) => setParams({ filter: e.target.value }, { replace: true })}>
          {FILTERS.map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
      </PageHeader>
      <RequestList filter={filter} page={page} onPageChange={(next) => setParams({ filter, page: String(next) })} />
    </>
  )
}
