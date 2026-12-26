import { Outlet } from 'react-router'
import { PageHeader } from '../../../components/layout/PageHeader'
import { Tabs } from '../../../components/ui/Tabs'

const TABS = [
  ['queue', 'Queue'],
  ['history', 'History'],
  ['wanted', 'Wanted'],
  ['conversions', 'Conversions'],
  ['blocklist', 'Blocklist'],
  ['import', 'Library Import'],
].map(([path, label]) => ({ to: `/activity/${path}`, label }))

export function ActivityPage() {
  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader title="Activity" />
      <Tabs tabs={TABS} />
      <div className="pt-6">
        <Outlet />
      </div>
    </div>
  )
}
