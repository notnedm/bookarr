import { Dialog, DialogBackdrop, DialogPanel } from '@headlessui/react'
import { XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { NavLink, Outlet, ScrollRestoration, useMatch } from 'react-router'
import { ContinueListening } from '../player/ContinueListening'
import { MiniPlayer } from '../player/MiniPlayer'
import { PlayerProvider } from '../player/PlayerProvider'
import { MAIN_NAV } from './nav'
import { NavBadge, Sidebar } from './Sidebar'
import { TopBar } from './TopBar'

export function Layout() {
  const [menuOpen, setMenuOpen] = useState(false)
  const closeMenu = () => setMenuOpen(false)
  const onHome = useMatch('/')

  return (
    <PlayerProvider>
      <div className="min-h-screen">
        <ScrollRestoration />
        <aside className="fixed inset-y-0 left-0 z-40 hidden w-64 lg:block">
          <Sidebar />
        </aside>

        <Dialog open={menuOpen} onClose={closeMenu} className="relative z-50 lg:hidden">
          <DialogBackdrop transition className="fixed inset-0 bg-gray-900/80 transition data-closed:opacity-0" />
          <DialogPanel transition className="fixed inset-y-0 left-0 w-64 transition data-closed:-translate-x-full">
            <Sidebar onNavigate={closeMenu} />
            <button type="button" onClick={closeMenu} aria-label="Close menu" className="absolute top-4 -right-10 text-gray-300">
              <XMarkIcon className="size-7" />
            </button>
          </DialogPanel>
        </Dialog>

        <div className="lg:pl-64">
          <TopBar onOpenMenu={() => setMenuOpen(true)} />
          <main className="relative isolate px-4 pt-2 pb-24 sm:px-6 lg:pb-10">
            {onHome && <ContinueListening />}
            <Outlet />
          </main>
          <MiniPlayer />
        </div>

        <nav className="fixed inset-x-0 bottom-0 z-30 flex border-t border-gray-700 bg-gray-800/95 pb-[env(safe-area-inset-bottom)] backdrop-blur lg:hidden">
          {MAIN_NAV.map(({ to, label, icon: Icon }) => (
            <NavLink
              key={to}
              to={to}
              end={to === '/'}
              className={({ isActive }) => `relative flex flex-1 flex-col items-center gap-0.5 py-2 text-[11px] font-medium ${isActive ? 'text-indigo-400' : 'text-gray-400'}`}
            >
              <Icon className="size-6" />
              {label}
              <span className="absolute top-0.5 left-1/2 ml-2">
                <NavBadge to={to} />
              </span>
            </NavLink>
          ))}
        </nav>
      </div>
    </PlayerProvider>
  )
}
