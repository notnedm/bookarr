import { Outlet } from 'react-router'
import { useBadges } from '../../../api/shellHooks'
import { PageHeader } from '../../../components/layout/PageHeader'
import { Badge, type BadgeColor } from '../../../components/ui/Badge'
import { Tabs } from '../../../components/ui/Tabs'

const TABS = [
  ['queue', 'Queue'],
  ['history', 'History'],
  ['wanted', 'Wanted'],
  ['conversions', 'Conversions'],
  ['blocklist', 'Blocklist'],
  ['import', 'Library Import'],
] as const

export function ActivityPage() {
  const activity = useBadges().data?.activity
  const counts: Partial<Record<(typeof TABS)[number][0], [number, BadgeColor]>> = activity
    ? { queue: [activity.importBlocked + activity.failed, 'red'], import: [activity.unmatched, 'yellow'] }
    : {}
  const tabs = TABS.map(([path, label]) => {
    const [count, color] = counts[path] ?? [0, 'gray']
    return {
      to: `/activity/${path}`,
      label: count ? (
        <span className="flex items-center gap-2">
          {label}
          <Badge color={color}>{count}</Badge>
        </span>
      ) : (
        label
      ),
    }
  })
  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader title="Activity" />
      <Tabs tabs={tabs} />
      <div className="pt-6">
        <Outlet />
      </div>
    </div>
  )
}
