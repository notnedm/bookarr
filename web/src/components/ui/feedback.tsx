import type { ComponentType, ReactNode, SVGProps } from 'react'

export function Spinner({ className = 'size-6' }: { className?: string }) {
  return (
    <svg className={`animate-spin ${className}`} viewBox="0 0 24 24" fill="none" role="status" aria-label="Loading">
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="3" className="opacity-25" />
      <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" strokeWidth="3" strokeLinecap="round" />
    </svg>
  )
}

export function Skeleton({ className = '' }: { className?: string }) {
  return <div aria-hidden className={`animate-pulse rounded-md bg-gray-800 ${className}`} />
}

interface EmptyStateProps {
  icon?: ComponentType<SVGProps<SVGSVGElement>>
  title: string
  description?: ReactNode
  action?: ReactNode
}

export function EmptyState({ icon: Icon, title, description, action }: EmptyStateProps) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 px-4 py-12 text-center">
      {Icon && <Icon className="size-12 text-gray-600" />}
      <h2 className="text-lg font-semibold text-gray-200">{title}</h2>
      {description && <p className="max-w-md text-sm text-gray-400">{description}</p>}
      {action}
    </div>
  )
}

/** value is 0..1. */
export function ProgressBar({ value, className = '' }: { value: number; className?: string }) {
  const percent = Math.round(Math.min(1, Math.max(0, value)) * 100)
  return (
    <div
      role="progressbar"
      aria-valuenow={percent}
      aria-valuemin={0}
      aria-valuemax={100}
      className={`h-2 overflow-hidden rounded-full bg-gray-700 ${className}`}
    >
      <div className="h-full rounded-full bg-gradient-to-r from-indigo-600 to-purple-600 transition-[width]" style={{ width: `${percent}%` }} />
    </div>
  )
}
