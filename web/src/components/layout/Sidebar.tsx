import { NavLink } from 'react-router'
import { useRequestCount } from '../../api/hooks'
import { Permission } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { Badge } from '../ui/Badge'
import { ADMIN_NAV, MAIN_NAV } from './nav'

/** Pending request count, for users who can act on requests. */
export function PendingBadge() {
  const { can } = useAuth()
  const pending = useRequestCount(can(Permission.ManageRequests)).data?.pending
  return pending ? <Badge color="yellow">{pending}</Badge> : null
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
      {to === '/requests' && <PendingBadge />}
    </NavLink>
  )

  return (
    <div className="flex h-full flex-col overflow-y-auto border-r border-gray-700 bg-gray-800 px-3 pb-6">
      <NavLink to="/" onClick={onNavigate} className="px-2 py-5">
        <img src="logo.svg" alt="Bookarr" className="h-10" />
      </NavLink>
      <nav className="flex flex-col gap-1">
        {MAIN_NAV.map(link)}
        {admin.length > 0 && (
          <>
            <hr className="my-3 border-gray-700" />
            {admin.map(link)}
          </>
        )}
      </nav>
    </div>
  )
}
