import {
  ArrowDownTrayIcon,
  BookmarkIcon,
  BookOpenIcon,
  Cog6ToothIcon,
  InboxStackIcon,
  MagnifyingGlassIcon,
  SparklesIcon,
  UsersIcon,
} from '@heroicons/react/24/outline'
import { Permission } from '../../api/types'

export const MAIN_NAV = [
  { to: '/', label: 'Discover', icon: SparklesIcon },
  { to: '/search', label: 'Search', icon: MagnifyingGlassIcon },
  { to: '/library', label: 'Library', icon: BookOpenIcon },
  { to: '/watchlist', label: 'Watchlist', icon: BookmarkIcon },
  { to: '/requests', label: 'Requests', icon: InboxStackIcon },
]

export const ADMIN_NAV = [
  { to: '/activity', label: 'Activity', icon: ArrowDownTrayIcon, permission: Permission.ManageLibrary },
  { to: '/users', label: 'Users', icon: UsersIcon, permission: Permission.ManageUsers },
  { to: '/settings', label: 'Settings', icon: Cog6ToothIcon, permission: Permission.ManageSettings },
]
