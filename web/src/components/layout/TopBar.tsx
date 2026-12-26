import { ArrowRightStartOnRectangleIcon, Bars3Icon, MagnifyingGlassIcon, UserIcon } from '@heroicons/react/24/outline'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { useAuth } from '../../auth/AuthProvider'
import { ConversionPill } from '../notifications/ConversionPill'
import { NotificationBell } from '../notifications/NotificationBell'
import { Dropdown } from '../ui/Dropdown'
import { Avatar } from './Avatar'

const DEBOUNCE_MS = 400

function SearchInput() {
  const { pathname } = useLocation()
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const onSearch = pathname === '/search'
  const query = onSearch ? (params.get('q') ?? '') : ''
  const [value, setValue] = useState(query)
  const timer = useRef<number>(undefined)
  const submitted = useRef(query)
  const input = useRef<HTMLInputElement>(null)

  // Follow URL changes made elsewhere (back button, links) without clobbering typing.
  useEffect(() => {
    if (query !== submitted.current) {
      window.clearTimeout(timer.current)
      submitted.current = query
      setValue(query)
    }
  }, [query])

  useEffect(() => {
    if (onSearch && !submitted.current) input.current?.focus()
    return () => window.clearTimeout(timer.current)
  }, [onSearch, pathname])

  function search(text: string) {
    window.clearTimeout(timer.current)
    const q = text.trim()
    if (q === submitted.current && onSearch) return
    if (!q && !onSearch) return
    submitted.current = q
    const next = new URLSearchParams(onSearch ? params : undefined)
    if (q) next.set('q', q)
    else next.delete('q')
    navigate({ pathname: '/search', search: next.toString() }, { replace: onSearch })
  }

  function submit(event: FormEvent) {
    event.preventDefault()
    search(value)
    input.current?.blur()
  }

  return (
    <form role="search" onSubmit={submit} className="relative min-w-0 flex-1">
      <MagnifyingGlassIcon className="pointer-events-none absolute top-1/2 left-4 size-5 -translate-y-1/2 text-gray-400" />
      <input
        ref={input}
        type="search"
        value={value}
        onChange={(e) => {
          const text = e.target.value
          setValue(text)
          window.clearTimeout(timer.current)
          timer.current = window.setTimeout(() => search(text), DEBOUNCE_MS)
        }}
        placeholder="Search books and authors"
        aria-label="Search"
        className="w-full rounded-full border border-gray-600 bg-gray-900/80 py-2 pr-4 pl-11 text-sm text-white placeholder:text-gray-400 focus:border-gray-400 focus:outline-none"
      />
    </form>
  )
}

export function TopBar({ onOpenMenu }: { onOpenMenu: () => void }) {
  const { user, logout } = useAuth()
  return (
    <header className="sticky top-0 z-30 flex items-center gap-3 bg-gray-900/80 px-4 py-3 backdrop-blur sm:px-6">
      <button type="button" onClick={onOpenMenu} aria-label="Open menu" className="text-gray-300 lg:hidden">
        <Bars3Icon className="size-6" />
      </button>
      <SearchInput />
      <ConversionPill />
      <NotificationBell />
      <Dropdown
        triggerLabel="Account menu"
        triggerClassName="rounded-full focus-visible:outline-2 focus-visible:outline-indigo-400"
        trigger={<Avatar user={user} />}
        header={
          <div className="border-b border-gray-600 px-4 py-2">
            <p className="truncate text-sm font-semibold text-white">{user.username}</p>
            <p className="truncate text-xs text-gray-400">{user.email}</p>
          </div>
        }
        items={[
          { label: 'Profile', icon: UserIcon, to: '/profile' },
          { label: 'Sign out', icon: ArrowRightStartOnRectangleIcon, onClick: () => void logout() },
        ]}
      />
    </header>
  )
}
