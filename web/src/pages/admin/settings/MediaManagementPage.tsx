import { FolderPlusIcon, TrashIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { api } from '../../../api/client'
import { useRootFolders } from '../../../api/hooks'
import { MEDIA_LABELS, MEDIA_TYPES, type ConversionSettings, type MediaManagementSettings, type MediaType, type RootFolder } from '../../../api/types'
import { EnvHint } from '../../../components/admin/EnvHint'
import { FolderPicker } from '../../../components/admin/FolderPicker'
import { Loadable } from '../../../components/admin/Loadable'
import { NAMING_TOKENS, previewName } from '../../../components/admin/naming'
import { SettingsForm } from '../../../components/admin/SettingsForm'
import { useAction } from '../../../components/admin/useAction'
import { useSettings } from '../../../components/admin/useSettings'
import { Badge, MediaPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { Checkbox, Select, TextInput, Toggle } from '../../../components/ui/form'
import { formatBytes } from '../../../components/ui/format'
import { ConfirmDialog, Modal } from '../../../components/ui/Modal'
import { SettingsRow } from '../../../components/ui/settings'
import { useToast } from '../../../components/ui/Toast'

const NAMING = [
  { media: 'Ebook', folder: 'ebookFolder', file: 'ebookFile', ext: 'epub', multi: false },
  { media: 'Audiobook', folder: 'audiobookFolder', file: 'audiobookFile', ext: 'm4b', multi: true },
] as const

export function MediaManagementPage() {
  const settings = useSettings<MediaManagementSettings>('settings/media-management')
  const { set, isEnvManaged, envVar } = settings
  return (
    <>
      <RootFolders />
      <SettingsForm title="Naming and import" settings={settings}>
        {(value) => (
          <>
            <SettingsRow label="Tokens" description="Use these in folder and file templates.">
              <ul className="flex flex-wrap gap-1.5">
                {NAMING_TOKENS.map((token) => (
                  <li key={token}>
                    <code className="rounded bg-gray-800 px-1.5 py-0.5 text-xs text-indigo-300">{token}</code>
                  </li>
                ))}
              </ul>
              <p className="mt-2 text-xs text-gray-500">{'{ - Part 00}'} numbers the files of a multi-file book and is left out for single files.</p>
            </SettingsRow>
            {NAMING.map(({ media, folder, file, ext, multi }) => (
              <SettingsRow key={media} label={`${media} naming`} description="Folder, then file name (without extension).">
                <div className="space-y-2">
                  <TextInput aria-label={`${media} folder template`} required disabled={isEnvManaged(folder)} value={value[folder]} onChange={(e) => set({ [folder]: e.target.value })} className="font-mono" />
                  <TextInput aria-label={`${media} file template`} required disabled={isEnvManaged(file)} value={value[file]} onChange={(e) => set({ [file]: e.target.value })} className="font-mono" />
                  <p className="text-xs break-all text-gray-400">
                    Example: {previewName(value[folder], ext)}/{previewName(value[file], ext)}.{ext}
                  </p>
                  {multi && (
                    <p className="text-xs break-all text-gray-400">
                      Multi-file: {previewName(value[folder], 'mp3')}/{previewName(value[file], 'mp3', 1)}.mp3
                    </p>
                  )}
                  <EnvHint vars={[envVar(folder), envVar(file)]} />
                </div>
              </SettingsRow>
            ))}
            <SettingsRow label="Import mode" htmlFor="importMode" description="Hardlink falls back to copy across filesystems.">
              <Select id="importMode" disabled={isEnvManaged('importMode')} value={value.importMode} onChange={(e) => set({ importMode: e.target.value as MediaManagementSettings['importMode'] })}>
                <option value="hardlink">Hardlink</option>
                <option value="copy">Copy</option>
                <option value="move">Move</option>
              </Select>
              <EnvHint vars={[envVar('importMode')]} />
            </SettingsRow>
            <SettingsRow label="Rename files" description="Apply the file template on import.">
              <Toggle label="Rename files" disabled={isEnvManaged('renameFiles')} checked={value.renameFiles} onChange={(renameFiles) => set({ renameFiles })} />
              <EnvHint vars={[envVar('renameFiles')]} />
            </SettingsRow>
            <SettingsRow label="Delete empty folders">
              <Toggle label="Delete empty folders" disabled={isEnvManaged('deleteEmptyFolders')} checked={value.deleteEmptyFolders} onChange={(deleteEmptyFolders) => set({ deleteEmptyFolders })} />
              <EnvHint vars={[envVar('deleteEmptyFolders')]} />
            </SettingsRow>
            <SettingsRow label="File permissions" htmlFor="fileChmod" description="Octal, for example 0644.">
              <TextInput id="fileChmod" required pattern="0?[0-7]{3}" disabled={isEnvManaged('fileChmod')} value={value.fileChmod} onChange={(e) => set({ fileChmod: e.target.value })} className="max-w-32 font-mono" />
              <EnvHint vars={[envVar('fileChmod')]} />
            </SettingsRow>
            <SettingsRow label="Folder permissions" htmlFor="folderChmod" description="Octal, for example 0755.">
              <TextInput id="folderChmod" required pattern="0?[0-7]{3}" disabled={isEnvManaged('folderChmod')} value={value.folderChmod} onChange={(e) => set({ folderChmod: e.target.value })} className="max-w-32 font-mono" />
              <EnvHint vars={[envVar('folderChmod')]} />
            </SettingsRow>
          </>
        )}
      </SettingsForm>
      <KindleConversionSettings />
    </>
  )
}

function KindleConversionSettings() {
  const settings = useSettings<ConversionSettings>('settings/conversion')
  const { set, isEnvManaged, envVar } = settings
  const { busy, run } = useAction()
  const toast = useToast()

  return (
    <SettingsForm title="Kindle conversion" description="Create a Kindle USB copy of ebooks that have no compatible file, using calibre." settings={settings}>
      {(value) => (
        <>
          <SettingsRow label="Enable conversion" description="Offer conversion from EPUB on the book page.">
            <Toggle label="Enable conversion" disabled={isEnvManaged('enabled')} checked={value.enabled} onChange={(enabled) => set({ enabled })} />
            <EnvHint vars={[envVar('enabled')]} />
          </SettingsRow>
          <SettingsRow label="ebook-convert path" htmlFor="ebookConvertPath" description="Leave empty to auto-detect.">
            <div className="flex gap-2">
              <TextInput id="ebookConvertPath" placeholder="Auto-detect" disabled={isEnvManaged('ebookConvertPath')} value={value.ebookConvertPath} onChange={(e) => set({ ebookConvertPath: e.target.value })} className="min-w-0 font-mono" />
              <Button
                variant="secondary"
                loading={!!busy}
                onClick={() =>
                  void run(
                    'test',
                    async () => {
                      const found = await api.post<{ path: string; version: string }>('settings/conversion/test', { ebookConvertPath: value.ebookConvertPath })
                      toast.success(`calibre ${found.version} found at ${found.path}`)
                    },
                    undefined,
                    false,
                  )
                }
              >
                Test
              </Button>
            </div>
            <EnvHint vars={[envVar('ebookConvertPath')]} />
            {value.detectedPath ? (
              <p className="mt-2 text-xs break-all text-gray-400">
                Using {value.detectedPath}
                {value.version && ` · calibre ${value.version}`}
              </p>
            ) : (
              <p className="mt-2 text-xs text-amber-300">calibre not found — install calibre or use the bookarr:calibre image</p>
            )}
          </SettingsRow>
          <SettingsRow label="Target format" htmlFor="kindleFormat">
            <Select id="kindleFormat" disabled={isEnvManaged('kindleFormat')} value={value.kindleFormat} onChange={(e) => set({ kindleFormat: e.target.value as ConversionSettings['kindleFormat'] })}>
              <option value="azw3">AZW3 (recommended)</option>
              <option value="mobi">MOBI</option>
            </Select>
            <EnvHint vars={[envVar('kindleFormat')]} />
          </SettingsRow>
        </>
      )}
    </SettingsForm>
  )
}

function RootFolders() {
  const { data, error } = useRootFolders()
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<RootFolder>()
  const { busy, run } = useAction()

  return (
    <section className="py-6">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-xl font-bold text-white">Root folders</h2>
        <Button onClick={() => setAdding(true)}>
          <FolderPlusIcon />
          Add root folder
        </Button>
      </div>
      <Loadable data={data} error={error}>
        {(folders) =>
          folders.length === 0 ? (
            <p className="mt-3 text-sm text-yellow-300">Add a root folder for each media type so books can be imported.</p>
          ) : (
            <ul className="mt-4 divide-y divide-gray-700 rounded-xl bg-gray-800 ring-1 ring-gray-700">
              {folders.map((folder) => (
                <li key={folder.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                  <span className="min-w-0 flex-1 basis-48 font-mono text-sm break-all text-gray-200">{folder.path}</span>
                  <MediaPill type={folder.mediaType} />
                  {folder.isDefault && <Badge color="indigo">Default</Badge>}
                  {folder.managedBy === 'env' && <Badge color="yellow">Environment</Badge>}
                  {folder.accessible ? <span className="text-xs text-gray-400">{formatBytes(folder.freeSpace)} free</span> : <Badge color="red">Not accessible</Badge>}
                  {folder.managedBy !== 'env' && (
                    <Button variant="ghost" size="sm" aria-label={`Remove ${folder.path}`} onClick={() => setRemoving(folder)}>
                      <TrashIcon />
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )
        }
      </Loadable>

      <Modal open={adding} onClose={() => setAdding(false)} title="Add root folder" size="lg">
        <AddRootFolder onDone={() => setAdding(false)} />
      </Modal>
      <ConfirmDialog
        open={!!removing}
        title="Remove root folder"
        message={`Remove ${removing?.path ?? ''}? Files on disk are kept.`}
        confirmLabel="Remove"
        loading={!!busy}
        onClose={() => setRemoving(undefined)}
        onConfirm={async () => {
          if (removing && (await run('remove', () => api.del(`settings/root-folders/${removing.id}`), 'Root folder removed'))) setRemoving(undefined)
        }}
      />
    </section>
  )
}

function AddRootFolder({ onDone }: { onDone: () => void }) {
  const [mediaType, setMediaType] = useState<MediaType>('ebook')
  const [isDefault, setDefault] = useState(true)
  const { busy, run } = useAction()

  async function add(path: string) {
    if (await run('add', () => api.post('settings/root-folders', { path, mediaType, isDefault }), 'Root folder added')) onDone()
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-4">
        <Select aria-label="Media type" value={mediaType} onChange={(e) => setMediaType(e.target.value as MediaType)}>
          {MEDIA_TYPES.map((type) => (
            <option key={type} value={type}>
              {MEDIA_LABELS[type]}
            </option>
          ))}
        </Select>
        <Checkbox label="Default for this media type" checked={isDefault} onChange={(e) => setDefault(e.target.checked)} />
      </div>
      <FolderPicker onSelect={(path) => !busy && void add(path)} />
    </div>
  )
}
