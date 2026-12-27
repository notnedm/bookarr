import { EllipsisVerticalIcon, ExclamationTriangleIcon, EyeIcon, EyeSlashIcon, ShieldCheckIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { Link } from 'react-router'
import useSWR from 'swr'
import { api, errorMessage } from '../../api/client'
import { Permission, type BookDTO, type HiddenBook, type HiddenScope } from '../../api/types'
import { useAuth } from '../../auth/AuthProvider'
import { useAction } from '../admin/useAction'
import { Badge } from '../ui/Badge'
import { Button, buttonClasses } from '../ui/Button'
import { Dropdown, type DropdownItem } from '../ui/Dropdown'
import { CoverImage } from './CoverImage'
import { bookPath } from './util'

/** Book page menu: keeping a book off Discover, and the admin marks. */
export function HideMenu({ book }: { book: BookDTO }) {
  const isAdmin = useAuth().can(Permission.ManageSettings)
  const { run } = useAction()
  const { foreignId, title, authors, coverUrl } = book

  const add = (path: string, scope: HiddenScope, success: string) =>
    void run(scope, () => api.post(path, { foreignId, title, authors, coverUrl, scope }), success)

  /** Removes every "hidden" entry covering this book, whichever record it was made under. */
  const unhide = (path: string) =>
    void run(
      'unhide',
      async () => {
        const query = new URLSearchParams({ foreignId, title, author: authors?.[0]?.name ?? '' })
        const entries = await api.get<HiddenBook[]>(`${path}?${query}`)
        await Promise.all(entries.filter((e) => e.scope === 'hidden').map((e) => api.del(`hidden/${e.id}`)))
      },
      'Shown on Discover again',
    )

  const items: DropdownItem[] = []
  if (book.hidden === 'me') items.push({ label: 'Show on Discover', icon: EyeIcon, onClick: () => unhide('hidden') })
  else if (!book.hidden) items.push({ label: 'Hide from Discover', icon: EyeSlashIcon, onClick: () => add('hidden', 'hidden', 'Hidden from Discover') })
  if (isAdmin) {
    items.push(
      book.hidden === 'everyone'
        ? { label: 'Show for everyone', icon: EyeIcon, onClick: () => unhide('hidden/everyone') }
        : { label: 'Hide for everyone', icon: EyeSlashIcon, onClick: () => add('hidden/everyone', 'hidden', 'Hidden for everyone') },
      book.sensitive
        ? { label: 'Not sensitive', icon: ShieldCheckIcon, onClick: () => add('hidden/everyone', 'allowed', 'Marked not sensitive') }
        : { label: 'Mark sensitive', icon: ExclamationTriangleIcon, onClick: () => add('hidden/everyone', 'sensitive', 'Marked sensitive') },
    )
  }
  if (!items.length) return null

  return (
    <Dropdown
      triggerLabel="Discover visibility"
      triggerClassName={buttonClasses('secondary', 'lg')}
      trigger={<EllipsisVerticalIcon />}
      items={items}
    />
  )
}

const SCOPE_LABELS: Record<HiddenScope, string> = { hidden: 'Hidden', sensitive: 'Sensitive', allowed: 'Not sensitive' }

/** The user's hidden books, or with `everyone` the entries applying to all users. */
export function HiddenList({ everyone = false }: { everyone?: boolean }) {
  const { data, error } = useSWR<HiddenBook[]>(everyone ? 'hidden/everyone' : 'hidden')
  const { busy, run } = useAction()

  if (!data) return <p className="text-sm text-gray-400">{error ? errorMessage(error) : 'Loading…'}</p>
  if (!data.length) return <p className="text-sm text-gray-400">No books here. Use the menu on a book page to add one.</p>

  return (
    <ul className="divide-y divide-gray-700 rounded-xl bg-gray-800 ring-1 ring-gray-700">
      {data.map((entry) => (
        <li key={entry.id} className="flex items-center gap-3 p-3">
          <div className="aspect-[2/3] w-10 shrink-0 overflow-hidden rounded">
            <CoverImage src={entry.coverUrl} title={entry.title} />
          </div>
          <div className="min-w-0 flex-1">
            <Link to={bookPath(entry.foreignId)} className="block truncate font-medium text-white hover:underline">
              {entry.title}
            </Link>
            <p className="truncate text-sm text-gray-400">{entry.authors.map((a) => a.name).join(', ')}</p>
          </div>
          {everyone && <Badge>{SCOPE_LABELS[entry.scope]}</Badge>}
          <Button
            variant="secondary"
            aria-label={`${everyone ? 'Remove' : 'Unhide'} ${entry.title}`}
            loading={busy === String(entry.id)}
            onClick={() => void run(String(entry.id), () => api.del(`hidden/${entry.id}`))}
          >
            <XMarkIcon />
            {everyone ? 'Remove' : 'Unhide'}
          </Button>
        </li>
      ))}
    </ul>
  )
}
