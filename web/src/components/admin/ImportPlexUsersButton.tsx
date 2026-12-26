import { UserPlusIcon } from '@heroicons/react/24/outline'
import { api } from '../../api/client'
import { Button, type ButtonVariant } from '../ui/Button'
import { useToast } from '../ui/Toast'
import { useAction } from './useAction'

export function ImportPlexUsersButton({ variant }: { variant?: ButtonVariant }) {
  const toast = useToast()
  const { busy, run } = useAction()
  return (
    <Button
      variant={variant}
      loading={!!busy}
      onClick={() =>
        void run('import', async () => {
          const { imported } = await api.post<{ imported: number }>('users/import-from-plex')
          toast.success(`Imported ${imported} user${imported === 1 ? '' : 's'} from Plex`)
        })
      }
    >
      <UserPlusIcon />
      Import Plex users
    </Button>
  )
}
