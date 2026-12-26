import { Button } from '../ui/Button'

interface PagerProps {
  page: number
  pageSize: number
  total: number
  onChange: (page: number) => void
}

export function Pager({ page, pageSize, total, onChange }: PagerProps) {
  const pages = Math.max(1, Math.ceil(total / pageSize))
  if (pages <= 1 && page <= 1) return null
  return (
    <div className="mt-4 flex items-center justify-between gap-3 text-sm text-gray-400">
      <Button variant="secondary" disabled={page <= 1} onClick={() => onChange(Math.min(page - 1, pages))}>
        Previous
      </Button>
      <span>
        Page {page} of {pages}
      </span>
      <Button variant="secondary" disabled={page >= pages} onClick={() => onChange(page + 1)}>
        Next
      </Button>
    </div>
  )
}
