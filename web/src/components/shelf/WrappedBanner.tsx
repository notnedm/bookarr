import { SparklesIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { wrappedYear } from './util'

/** Promotes the year's Wrapped from 1 December to 15 January. */
export function WrappedBanner() {
  const now = new Date()
  const year = wrappedYear(now)
  const inSeason = now.getMonth() === 11 || year < now.getFullYear()
  const key = `bookarr.wrappedBanner.${year}`
  const [dismissed, setDismissed] = useState(() => localStorage.getItem(key) !== null)
  if (!inSeason || dismissed) return null

  return (
    <div className="flex items-center gap-3 rounded-xl bg-gradient-to-r from-indigo-600 via-purple-600 to-pink-600 p-4 text-white shadow-lg">
      <SparklesIcon className="size-8 shrink-0" />
      <Link to={`/wrapped/${year}`} className="min-w-0 flex-1 hover:underline">
        <span className="block font-bold">Your {year} in books is ready</span>
        <span className="block text-sm text-white/80">See your Bookarr Wrapped</span>
      </Link>
      <button
        type="button"
        aria-label="Dismiss"
        onClick={() => {
          localStorage.setItem(key, '1')
          setDismissed(true)
        }}
        className="rounded-full p-1 hover:bg-white/20"
      >
        <XMarkIcon className="size-5" />
      </button>
    </div>
  )
}
