import { Link, NavLink } from 'react-router'
import { useStatus } from '../../api/hooks'
import { isDevBuild, useBadges, useUpdateInfo, versionLabel } from '../../api/shellHooks'
import { Permission } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { Badge } from '../ui/Badge'
import { ADMIN_NAV, MAIN_NAV } from './nav'

/** What needs action behind a navigation entry. */
export function NavBadge({ to }: { to: string }) {
  const badges = useBadges().data
  if (!badges) return null
  const { requests, activity } = badges
  const count = to === '/requests' ? requests.needsAction : to === '/activity' ? activity.needsAction : 0
  if (!count) return null
  const failing = to === '/activity' && activity.importBlocked + activity.failed > 0
  return (
    <Badge color={failing ? 'red' : 'yellow'}>
      {count > 99 ? '99+' : count}
      <span className="sr-only"> need action</span>
    </Badge>
  )
}

function VersionBlock({ onNavigate }: { onNavigate?: () => void }) {
  const manager = useAuth().can(Permission.ManageSettings)
  const version = useStatus().data?.version
  const update = useUpdateInfo(manager).data
  if (!version) return null

  let status: [label: string, dot: string, text: string] | undefined
  if (update?.enabled) {
    if (isDevBuild(version)) status = ['Development build', 'bg-gray-500', 'text-gray-400']
    else if (update.updateAvailable) status = ['Update available', 'bg-amber-400', 'text-amber-300']
    else if (update.latest) status = ['Up to date', 'bg-green-500', 'text-gray-400']
  }
  const name = <p className="truncate text-sm font-semibold text-gray-300">Bookarr {versionLabel(version)}</p>
  const box = 'mt-3 block shrink-0 rounded-lg bg-gray-900/60 px-3 py-2 ring-1 ring-gray-700'
  if (!manager) return <div className={box}>{name}</div>
  return (
    <Link to="/settings/about" onClick={onNavigate} className={`${box} transition hover:ring-gray-500`}>
      {name}
      {status && (
        <p className={`flex items-center gap-1.5 text-xs ${status[2]}`}>
          <span aria-hidden className={`size-2 rounded-full ${status[1]}`} />
          {status[0]}
        </p>
      )}
    </Link>
  )
}

export function Sidebar({ onNavigate }: { onNavigate?: () => void }) {
  const { can } = useAuth()
  const admin = ADMIN_NAV.filter((item) => can(item.permission))

  const link = ({ to, label, icon: Icon }: (typeof MAIN_NAV)[number]) => (
    <NavLink
      key={to}
      to={to}
      end={to === '/'}
      onClick={onNavigate}
      className={({ isActive }) =>
        `flex items-center gap-3 rounded-md px-3 py-2.5 text-base font-medium transition ${
          isActive ? 'bg-gradient-to-br from-indigo-600 to-purple-600 text-white shadow' : 'text-gray-300 hover:bg-gray-700 hover:text-white'
        }`
      }
    >
      <Icon className="size-6 shrink-0" />
      <span className="flex-1">{label}</span>
      <NavBadge to={to} />
    </NavLink>
  )

  return (
    <div className="flex h-full flex-col border-r border-gray-700 bg-gray-800 px-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))]">
      <NavLink to="/" onClick={onNavigate} className="shrink-0 px-2 py-5">
        <img src="logo.svg" alt="Bookarr" className="h-10" />
      </NavLink>
      <nav aria-label="Main" className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
        {MAIN_NAV.map(link)}
      </nav>
      {admin.length > 0 && (
        <nav aria-label="Administration" className="flex shrink-0 flex-col gap-1 border-t border-gray-700 pt-3">
          {admin.map(link)}
        </nav>
      )}
      <VersionBlock onNavigate={onNavigate} />
    </div>
  )
}
