import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import useSWR from 'swr'
import type { UserDTO } from '../../../api/types'
import { useAuth } from '../../../auth/AuthProvider'
import { Loadable } from '../../../components/admin/Loadable'
import { permissionSummary } from '../../../components/admin/permissions'
import { ProviderBadge } from '../../../components/admin/ProviderBadge'
import { DeleteUserDialog, EditPermissionsModal, ResetPasswordModal } from '../../../components/admin/UserDialogs'
import { Avatar } from '../../../components/layout/Avatar'
import { Badge } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { formatDate } from '../../../components/ui/format'
import { ActivityTime } from './ActivityTime'

export function UserPage() {
  const { id = '' } = useParams()
  const { data, error } = useSWR<UserDTO>(`users/${encodeURIComponent(id)}`)
  const [dialog, setDialog] = useState<'edit' | 'delete' | 'password'>()
  const { user: me } = useAuth()
  const navigate = useNavigate()

  return (
    <div className="mx-auto max-w-3xl pt-4">
      <Link to="/users" className="text-sm text-indigo-400 hover:underline">
        ← All users
      </Link>
      <Loadable data={data} error={error}>
        {(user) => (
          <section className="mt-4 rounded-xl bg-gray-800 p-6 ring-1 ring-gray-700">
            <div className="flex flex-wrap items-center gap-4">
              <Avatar user={user} className="size-16" />
              <div className="min-w-0 flex-1">
                <h1 className="text-2xl font-bold break-words text-white">{user.username}</h1>
                <p className="truncate text-sm text-gray-400">{user.email}</p>
              </div>
              <ProviderBadge provider={user.authProvider} />
              {user.isOwner && <Badge color="indigo">Owner</Badge>}
            </div>
            <dl className="mt-6 grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
              <dt className="text-gray-500">Permissions</dt>
              <dd>{permissionSummary(user.permissions)}</dd>
              <dt className="text-gray-500">Requests</dt>
              <dd>{user.requestCount}</dd>
              <dt className="text-gray-500">Joined</dt>
              <dd>{formatDate(user.createdAt)}</dd>
              <dt className="text-gray-500">Last sign-in</dt>
              <dd>
                <ActivityTime iso={user.lastLoginAt} />
              </dd>
              <dt className="text-gray-500">Last active</dt>
              <dd>
                <ActivityTime iso={user.lastSeenAt} />
              </dd>
            </dl>
            <div className="mt-6 flex flex-wrap justify-end gap-2">
              {user.authProvider === 'local' && (!user.isOwner || me.isOwner) && (
                <Button variant="secondary" onClick={() => setDialog('password')}>
                  Reset password
                </Button>
              )}
              {!user.isOwner && (
                <>
                  <Button variant="secondary" onClick={() => setDialog('edit')}>
                    Edit permissions
                  </Button>
                  <Button variant="danger" onClick={() => setDialog('delete')}>
                    Delete user
                  </Button>
                </>
              )}
            </div>
            <ResetPasswordModal user={dialog === 'password' ? user : undefined} onClose={() => setDialog(undefined)} />
            <EditPermissionsModal user={dialog === 'edit' ? user : undefined} onClose={() => setDialog(undefined)} />
            <DeleteUserDialog user={dialog === 'delete' ? user : undefined} onClose={() => setDialog(undefined)} onDeleted={() => navigate('/users')} />
          </section>
        )}
      </Loadable>
    </div>
  )
}
