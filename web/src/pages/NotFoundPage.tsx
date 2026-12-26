import { Link } from 'react-router'
import { buttonClasses } from '../components/ui/Button'
import { EmptyState } from '../components/ui/feedback'

export function NotFoundPage() {
  return (
    <EmptyState
      title="404 — Page not found"
      description="This page isn't on any shelf."
      action={
        <Link to="/" className={buttonClasses()}>
          Back to Discover
        </Link>
      }
    />
  )
}
