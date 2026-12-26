import { useEffect, useRef, type ReactNode } from 'react'
import { NavLink, useLocation } from 'react-router'

export interface Tab {
  label: ReactNode
  to: string
  /** Only mark active on an exact path match. */
  end?: boolean
}

export function Tabs({ tabs }: { tabs: Tab[] }) {
  const ref = useRef<HTMLElement>(null)
  const { pathname } = useLocation()
  // The bar scrolls sideways on narrow screens; keep the active tab in view.
  useEffect(() => {
    ref.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [pathname])
  return (
    <nav ref={ref} className="scrollbar-none flex gap-6 overflow-x-auto border-b border-gray-700">
      {tabs.map((tab) => (
        <NavLink
          key={tab.to}
          to={tab.to}
          end={tab.end}
          className={({ isActive }) =>
            `-mb-px border-b-2 px-1 py-3 text-sm font-medium whitespace-nowrap transition ${
              isActive ? 'border-indigo-500 text-indigo-400' : 'border-transparent text-gray-400 hover:border-gray-500 hover:text-gray-200'
            }`
          }
        >
          {tab.label}
        </NavLink>
      ))}
    </nav>
  )
}
