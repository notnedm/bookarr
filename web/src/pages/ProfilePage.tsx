import { useState } from 'react'
import { Permission } from '../api/types'
import { useAuth } from '../auth/AuthProvider'
import { HiddenList } from '../components/book/HideMenu'
import { ChangePasswordSection } from '../components/ChangePasswordSection'
import { KoboSection } from '../components/KoboSection'
import { Avatar } from '../components/layout/Avatar'
import { RequestList } from '../components/requests/RequestList'
import { Badge } from '../components/ui/Badge'
import { formatDate } from '../components/ui/format'

export function ProfilePage() {
  const { user, can } = useAuth()
  const [page, setPage] = useState(1)
  const role = user.isOwner ? 'Owner' : can(Permission.Admin) ? 'Admin' : 'User'

  return (
    <div className="mx-auto max-w-5xl">
      <section className="mb-8 flex flex-col items-center gap-4 rounded-xl bg-gray-800 p-6 text-center ring-1 ring-gray-700 sm:flex-row sm:text-left">
        <Avatar user={user} className="size-20" />
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-2xl font-bold text-white">{user.username}</h1>
          {user.email && <p className="truncate text-sm text-gray-400">{user.email}</p>}
          <p className="mt-2 flex flex-wrap items-center justify-center gap-2 text-sm text-gray-400 sm:justify-start">
            <Badge color="indigo">{role}</Badge>
            Joined {formatDate(user.createdAt)}
          </p>
        </div>
        <div>
          <p className="text-3xl font-bold text-white">{user.requestCount}</p>
          <p className="text-sm text-gray-400">Requests</p>
        </div>
      </section>
      {user.authProvider === 'local' && <ChangePasswordSection />}
      {can(Permission.Download) && <KoboSection />}
      <h2 className="mb-4 text-xl font-bold text-white">My requests</h2>
      <RequestList filter="all" mine page={page} onPageChange={setPage} />
      <h2 className="mt-8 mb-4 text-xl font-bold text-white">Hidden books</h2>
      <HiddenList />
    </div>
  )
}
