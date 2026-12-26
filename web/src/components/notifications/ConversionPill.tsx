import { Link } from 'react-router'
import { isActiveConversion, useConversions } from '../../api/liveHooks'
import { Permission } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { Spinner } from '../ui/feedback'

/** Compact state of the user's own Kindle conversions; hidden when none are active. */
export function ConversionPill() {
  const { user, can } = useAuth()
  const { data } = useConversions()
  const manager = can(Permission.ManageLibrary)
  // Without MANAGE_LIBRARY the list only holds the user's own jobs.
  const mine = data?.filter((c) => isActiveConversion(c) && (!manager || c.requestedBy?.id === user.id)) ?? []
  const job = mine.find((c) => c.status === 'running') ?? mine.sort((a, b) => (a.queuePosition ?? 0) - (b.queuePosition ?? 0))[0]
  if (!job) return null

  const label =
    job.status === 'running' ? `Converting ${Math.round(job.progress * 100)}%` : job.queuePosition ? `Queued #${job.queuePosition}` : 'Queued'
  const className = 'flex shrink-0 items-center gap-1.5 rounded-full bg-indigo-500/15 px-2.5 py-1 text-xs font-medium whitespace-nowrap text-indigo-300 ring-1 ring-indigo-500/30'
  const content = (
    <>
      {job.status === 'running' && <Spinner className="size-3" />}
      {label}
    </>
  )
  return manager ? (
    <Link to="/activity/conversions" title={job.bookTitle} className={className}>
      {content}
    </Link>
  ) : (
    <span title={job.bookTitle} className={className}>
      {content}
    </span>
  )
}
