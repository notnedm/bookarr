import { StarIcon } from '@heroicons/react/20/solid'

interface StarRatingProps {
  /** 1..5; 0 or absent = unrated. */
  value?: number
  /** Omit for a read-only rating. Picking the current rating reports 0. */
  onChange?: (rating: number) => void
  className?: string
}

const STARS = [1, 2, 3, 4, 5]

export function StarRating({ value = 0, onChange, className = 'size-4' }: StarRatingProps) {
  const star = (n: number) => <StarIcon className={`${className} ${n <= value ? 'text-yellow-400' : 'text-gray-600'}`} />
  if (!onChange) {
    return (
      <span role="img" aria-label={value ? `Rated ${value} of 5` : 'Not rated'} className="inline-flex">
        {STARS.map((n) => (
          <span key={n}>{star(n)}</span>
        ))}
      </span>
    )
  }
  return (
    <div role="group" aria-label="Your rating" className="inline-flex">
      {STARS.map((n) => (
        <button
          key={n}
          type="button"
          onClick={() => onChange(n === value ? 0 : n)}
          aria-label={`${n} star${n > 1 ? 's' : ''}`}
          aria-pressed={n === value}
          className="rounded p-0.5 transition hover:scale-110 focus-visible:outline-2 focus-visible:outline-indigo-400"
        >
          {star(n)}
        </button>
      ))}
    </div>
  )
}
