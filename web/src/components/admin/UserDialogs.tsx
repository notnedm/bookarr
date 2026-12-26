import { useState } from 'react'
import { api } from '../../api/client'
import { Permission, type UserDTO } from '../../api/types'
import { isValidNewPassword, NewPasswordFields } from '../../auth/NewPasswordFields'
import { Button } from '../ui/Button'
import { TextInput } from '../ui/form'
import { ConfirmDialog, Modal } from '../ui/Modal'
import { Field } from './Field'
import { PermissionFields } from './permissions'
import { useAction } from './useAction'

/** Edit dialog for the permissions of a non-owner user; closed while user is undefined. */
export function EditPermissionsModal({ user, onClose }: { user: UserDTO | undefined; onClose: () => void }) {
  return (
    <Modal open={!!user} onClose={onClose} title={`Permissions of ${user?.username ?? ''}`}>
      {user && <PermissionsForm user={user} onClose={onClose} />}
    </Modal>
  )
}

function PermissionsForm({ user, onClose }: { user: UserDTO; onClose: () => void }) {
  const [permissions, setPermissions] = useState(user.permissions)
  const { busy, run } = useAction()
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault()
        if (await run('save', () => api.put(`users/${user.id}`, { permissions }), 'Permissions saved')) onClose()
      }}
    >
      <PermissionFields value={permissions} onChange={setPermissions} />
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" loading={!!busy}>
          Save
        </Button>
      </div>
    </form>
  )
}

interface DeleteUserDialogProps {
  user: UserDTO | undefined
  onClose: () => void
  onDeleted?: () => void
}

export function DeleteUserDialog({ user, onClose, onDeleted }: DeleteUserDialogProps) {
  const { busy, run } = useAction()
  return (
    <ConfirmDialog
      open={!!user}
      title="Delete user"
      message={`Delete ${user?.username ?? ''}? Their requests are deleted too.`}
      confirmLabel="Delete"
      loading={!!busy}
      onClose={onClose}
      onConfirm={async () => {
        if (!user) return
        if (await run('delete', () => api.del(`users/${user.id}`), 'User deleted')) {
          onClose()
          onDeleted?.()
        }
      }}
    />
  )
}

export function CreateUserModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  return (
    <Modal open={open} onClose={onClose} title="Create local user">
      <CreateUserForm onClose={onClose} />
    </Modal>
  )
}

function CreateUserForm({ onClose }: { onClose: () => void }) {
  const [username, setUsername] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [permissions, setPermissions] = useState<number>(Permission.Request | Permission.Download)
  const { busy, run } = useAction()
  return (
    <form
      className="space-y-4"
      onSubmit={async (e) => {
        e.preventDefault()
        const body = { username: username.trim(), email: email.trim() || undefined, password, permissions }
        if (await run('create', () => api.post('users', body), 'User created')) onClose()
      }}
    >
      <Field label="Username">
        <TextInput autoComplete="off" autoCapitalize="none" required value={username} onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field label="Email (optional)">
        <TextInput type="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} />
      </Field>
      <NewPasswordFields password={password} confirm={confirm} onPasswordChange={setPassword} onConfirmChange={setConfirm} />
      <PermissionFields value={permissions} onChange={setPermissions} />
      <div className="flex justify-end gap-2 pt-2">
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" loading={!!busy} disabled={!username.trim() || !isValidNewPassword(password, confirm)}>
          Create user
        </Button>
      </div>
    </form>
  )
}

/** Sets a new password for a local user; closed while user is undefined. */
export function ResetPasswordModal({ user, onClose }: { user: UserDTO | undefined; onClose: () => void }) {
  return (
    <Modal open={!!user} onClose={onClose} title={`Reset password of ${user?.username ?? ''}`}>
      {user && <ResetPasswordForm user={user} onClose={onClose} />}
    </Modal>
  )
}

function ResetPasswordForm({ user, onClose }: { user: UserDTO; onClose: () => void }) {
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const { busy, run } = useAction()
  return (
    <form
      className="space-y-4"
      onSubmit={async (e) => {
        e.preventDefault()
        if (await run('reset', () => api.put(`users/${user.id}/password`, { password }), 'Password reset')) onClose()
      }}
    >
      <p>Their other sessions are signed out.</p>
      <NewPasswordFields label="New password" password={password} confirm={confirm} onPasswordChange={setPassword} onConfirmChange={setConfirm} />
      <div className="flex justify-end gap-2 pt-2">
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" loading={!!busy} disabled={!isValidNewPassword(password, confirm)}>
          Reset password
        </Button>
      </div>
    </form>
  )
}
