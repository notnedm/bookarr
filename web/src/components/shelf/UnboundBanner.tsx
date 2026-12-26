import { SparklesIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { useUnboundYears } from '../../api/shelfHooks'
import { unboundYear } from './util'

/** Promotes the year's Unbound from 1 December to 15 January. */
export function UnboundBanner() {
  const now = new Date()
  const year = unboundYear(now)
  const inSeason = now.getMonth() === 11 || year < now.getFullYear()
  const key = `bookarr.unboundBanner.${year}`
  const [dismissed, setDismissed] = useState(() => localStorage.getItem(key) !== null)
  const years = useUnboundYears(inSeason && !dismissed).data?.years
  if (!inSeason || dismissed || !years?.includes(year)) return null

  return (
    <div className="flex items-center gap-3 rounded-xl bg-gradient-to-r from-indigo-600 via-purple-600 to-pink-600 p-4 text-white shadow-lg">
      <SparklesIcon className="size-8 shrink-0" />
      <Link to={`/unbound/${year}`} className="min-w-0 flex-1 hover:underline">
        <span className="block font-bold">Your {year} in books is ready</span>
        <span className="block text-sm text-white/80">See your {year} Unbound</span>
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
