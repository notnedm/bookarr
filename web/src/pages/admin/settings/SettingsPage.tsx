import { Outlet } from 'react-router'
import { PageHeader } from '../../../components/layout/PageHeader'
import { Tabs } from '../../../components/ui/Tabs'

const TABS = [
  ['general', 'General'],
  ['plex', 'Plex'],
  ['media-management', 'Media Management'],
  ['profiles', 'Profiles'],
  ['prowlarr', 'Prowlarr'],
  ['indexers', 'Indexers'],
  ['download-clients', 'Download Clients'],
  ['metadata', 'Metadata'],
  ['acquisition', 'Acquisition'],
  ['notifications', 'Notifications'],
  ['jobs', 'Jobs'],
  ['about', 'About'],
].map(([path, label]) => ({ to: `/settings/${path}`, label }))

export function SettingsPage() {
  return (
    <div className="mx-auto max-w-5xl">
      <PageHeader title="Settings" />
      <Tabs tabs={TABS} />
      <Outlet />
    </div>
  )
}
