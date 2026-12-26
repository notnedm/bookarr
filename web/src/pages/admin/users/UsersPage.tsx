import { ChevronDownIcon, ChevronUpIcon, ChevronUpDownIcon, KeyIcon, PencilSquareIcon, PlusIcon, TrashIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import useSWR from 'swr'
import { useAuthMethodEnabled } from '../../../api/hooks'
import type { UserDTO } from '../../../api/types'
import { useAuth } from '../../../auth/AuthProvider'
import { Loadable } from '../../../components/admin/Loadable'
import { ImportPlexUsersButton } from '../../../components/admin/ImportPlexUsersButton'
import { permissionSummary } from '../../../components/admin/permissions'
import { ProviderBadge } from '../../../components/admin/ProviderBadge'
import { CreateUserModal, DeleteUserDialog, EditPermissionsModal, ResetPasswordModal } from '../../../components/admin/UserDialogs'
import { Avatar } from '../../../components/layout/Avatar'
import { PageHeader } from '../../../components/layout/PageHeader'
import { Badge } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { formatDate } from '../../../components/ui/format'
import { Table, TBody, Td, Th, THead, Tr } from '../../../components/ui/Table'
import { ActivityTime } from './ActivityTime'

type SignInSort = 'descending' | 'ascending' | undefined

/** Users who never signed in count as the oldest. */
function bySignIn(users: UserDTO[], sort: SignInSort): UserDTO[] {
  if (!sort) return users
  const direction = sort === 'ascending' ? 1 : -1
  return users.toSorted((a, b) => direction * (a.lastLoginAt ?? '').localeCompare(b.lastLoginAt ?? ''))
}

export function UsersPage() {
  const { data, error } = useSWR<UserDTO[]>('users')
  const [editing, setEditing] = useState<UserDTO>()
  const [deleting, setDeleting] = useState<UserDTO>()
  const [resetting, setResetting] = useState<UserDTO>()
  const [creating, setCreating] = useState(false)
  const [signInSort, setSignInSort] = useState<SignInSort>()
  const { user: me } = useAuth()
  const localEnabled = useAuthMethodEnabled('local')
  const plexEnabled = useAuthMethodEnabled('plex')
  const SortIcon = signInSort === 'descending' ? ChevronDownIcon : signInSort === 'ascending' ? ChevronUpIcon : ChevronUpDownIcon

  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader title="Users">
        {localEnabled && (
          <Button onClick={() => setCreating(true)}>
            <PlusIcon />
            Create local user
          </Button>
        )}
        {plexEnabled && <ImportPlexUsersButton />}
      </PageHeader>
      <Loadable data={data} error={error}>
        {(users) => (
          <Table>
            <THead>
              <Tr>
                <Th>User</Th>
                <Th>Permissions</Th>
                <Th>Requests</Th>
                <Th>Created</Th>
                <Th aria-sort={signInSort}>
                  <button
                    type="button"
                    onClick={() => setSignInSort((sort) => (sort === 'descending' ? 'ascending' : sort ? undefined : 'descending'))}
                    className="inline-flex items-center gap-1 uppercase hover:text-white"
                  >
                    Last sign-in
                    <SortIcon className="size-4" />
                  </button>
                </Th>
                <Th />
              </Tr>
            </THead>
            <TBody>
              {bySignIn(users, signInSort).map((user) => (
                <Tr key={user.id}>
                  <Td>
                    <div className="flex items-center gap-3">
                      <Avatar user={user} />
                      <div>
                        <Link to={`/users/${user.id}`} className="font-medium text-white hover:underline">
                          {user.username}
                        </Link>
                        <p className="text-xs text-gray-500">{user.email}</p>
                      </div>
                      <ProviderBadge provider={user.authProvider} />
                      {user.isOwner && <Badge color="indigo">Owner</Badge>}
                    </div>
                  </Td>
                  <Td className="min-w-48">{permissionSummary(user.permissions)}</Td>
                  <Td>{user.requestCount}</Td>
                  <Td className="whitespace-nowrap">{formatDate(user.createdAt)}</Td>
                  <Td className="whitespace-nowrap">
                    <ActivityTime iso={user.lastLoginAt} />
                  </Td>
                  <Td>
                    <div className="flex justify-end gap-1">
                      {user.authProvider === 'local' && (!user.isOwner || me.isOwner) && (
                        <Button variant="ghost" size="sm" aria-label={`Reset password of ${user.username}`} title="Reset password" onClick={() => setResetting(user)}>
                          <KeyIcon />
                        </Button>
                      )}
                      {!user.isOwner && (
                        <>
                          <Button variant="ghost" size="sm" aria-label={`Edit ${user.username}`} onClick={() => setEditing(user)}>
                            <PencilSquareIcon />
                          </Button>
                          <Button variant="ghost" size="sm" aria-label={`Delete ${user.username}`} onClick={() => setDeleting(user)}>
                            <TrashIcon />
                          </Button>
                        </>
                      )}
                    </div>
                  </Td>
                </Tr>
              ))}
            </TBody>
          </Table>
        )}
      </Loadable>
      <CreateUserModal open={creating} onClose={() => setCreating(false)} />
      <ResetPasswordModal user={resetting} onClose={() => setResetting(undefined)} />
      <EditPermissionsModal user={editing} onClose={() => setEditing(undefined)} />
      <DeleteUserDialog user={deleting} onClose={() => setDeleting(undefined)} />
    </div>
  )
}
