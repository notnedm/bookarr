import { ExclamationTriangleIcon } from '@heroicons/react/24/outline'
import type { ReactNode } from 'react'
import { errorMessage } from '../../api/client'
import { EmptyState, Skeleton } from '../ui/feedback'

interface LoadableProps<T> {
  data: T | undefined
  error: unknown
  children: (data: T) => ReactNode
}

/** Skeleton while loading, error state when nothing could be loaded. */
export function Loadable<T>({ data, error, children }: LoadableProps<T>) {
  if (data !== undefined) return <>{children(data)}</>
  if (error) return <EmptyState icon={ExclamationTriangleIcon} title="Couldn't load this page" description={errorMessage(error)} />
  return (
    <div className="space-y-3 py-6">
      {Array.from({ length: 4 }, (_, i) => (
        <Skeleton key={i} className="h-14" />
      ))}
    </div>
  )
}
