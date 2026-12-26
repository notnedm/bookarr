import { formatRelativeTime } from '../../../components/ui/format'

/** Relative time with the exact instant on hover; "Never" when absent. */
export function ActivityTime({ iso }: { iso?: string }) {
  if (!iso) return <span className="text-gray-500">Never</span>
  return (
    <time dateTime={iso} title={iso}>
      {formatRelativeTime(iso)}
    </time>
  )
}
