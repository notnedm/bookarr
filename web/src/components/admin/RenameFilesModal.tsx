import { errorMessage } from '../../api/client'
import { renameFiles, useRenamePlan } from '../../api/renameHooks'
import { MediaPill } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Spinner } from '../ui/feedback'
import { Modal } from '../ui/Modal'
import { useAction } from './useAction'

interface RenameFilesModalProps {
  bookId: number
  open: boolean
  onClose: () => void
}

/** Lists what the naming templates would move, and moves it. */
export function RenameFilesModal({ bookId, open, onClose }: RenameFilesModalProps) {
  const { data, error, isValidating } = useRenamePlan(bookId, open)
  const { busy, run } = useAction()
  const files = data?.files ?? []

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Rename files"
      size="lg"
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            Cancel
          </Button>
          <Button
            loading={!!busy}
            disabled={files.length === 0 || isValidating || !!error}
            onClick={async () => {
              if (await run('rename', () => renameFiles(bookId), 'Files renamed')) onClose()
            }}
          >
            Rename
          </Button>
        </>
      }
    >
      {error ? (
        <p className="text-red-300">{errorMessage(error)}</p>
      ) : !data ? (
        <Spinner className="mx-auto size-6" />
      ) : files.length === 0 ? (
        <p className="text-gray-400">Nothing to rename.</p>
      ) : (
        <ul className="max-h-96 divide-y divide-gray-700 overflow-y-auto rounded-lg border border-gray-700">
          {files.map((file) => (
            <li key={file.fileId} className="space-y-1 px-3 py-2">
              <MediaPill type={file.mediaType} />
              <p className="font-mono text-xs break-all text-gray-500">
                <span className="sr-only">From </span>
                {file.from}
              </p>
              <p className="font-mono text-xs break-all text-gray-200">
                <span aria-hidden>→ </span>
                <span className="sr-only">To </span>
                {file.to}
              </p>
            </li>
          ))}
        </ul>
      )}
    </Modal>
  )
}
