import { ArrowDownIcon, ArrowUpIcon, PlusIcon, XMarkIcon } from '@heroicons/react/24/outline'
import { useState, type FormEvent } from 'react'
import { api } from '../../../api/client'
import { useQualityProfiles } from '../../../api/hooks'
import { MEDIA_LABELS, MEDIA_TYPES, type MediaType, type QualityProfile } from '../../../api/types'
import { LanguagePicker } from '../../../components/admin/LanguagePicker'
import { Loadable } from '../../../components/admin/Loadable'
import { useAction } from '../../../components/admin/useAction'
import { Badge, MediaPill } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { Checkbox, Select, TextInput } from '../../../components/ui/form'
import { languageName } from '../../../components/ui/format'
import { ConfirmDialog, Modal } from '../../../components/ui/Modal'

const FORMATS: Record<MediaType, string[]> = {
  ebook: ['epub', 'azw3', 'mobi', 'pdf', 'cbz', 'cbr', 'fb2', 'djvu', 'txt'],
  audiobook: ['m4b', 'mp3', 'm4a', 'flac', 'ogg', 'opus', 'aac', 'wma'],
}

const NEW_PROFILE: QualityProfile = {
  id: 0,
  name: '',
  mediaType: 'ebook',
  formats: ['epub'],
  cutoffFormat: 'epub',
  minBitrateKbps: 0,
  languages: [],
  minSizeMb: 0,
  maxSizeMb: 0,
  rejectAbridged: false,
  upgradeAllowed: true,
  isDefault: false,
}

export function ProfilesPage() {
  const { data, error } = useQualityProfiles()
  const [editing, setEditing] = useState<QualityProfile>()
  const [removing, setRemoving] = useState<QualityProfile>()
  const { busy, run } = useAction()

  return (
    <section className="py-6">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-xl font-bold text-white">Quality profiles</h2>
        <Button onClick={() => setEditing(NEW_PROFILE)}>
          <PlusIcon />
          Add profile
        </Button>
      </div>
      <Loadable data={data} error={error}>
        {(profiles) => (
          <ul className="mt-4 grid gap-4 sm:grid-cols-2">
            {profiles.map((profile) => (
              <li key={profile.id} className="flex flex-col gap-3 rounded-xl bg-gray-800 p-4 ring-1 ring-gray-700">
                <div className="flex items-center gap-2">
                  <h3 className="min-w-0 flex-1 truncate font-bold text-white">{profile.name}</h3>
                  {profile.isDefault && <Badge color="indigo">Default</Badge>}
                  <MediaPill type={profile.mediaType} />
                </div>
                <p className="flex flex-wrap gap-1">
                  {profile.formats.map((format) => (
                    <Badge key={format} color={format === profile.cutoffFormat ? 'green' : 'gray'}>
                      {format.toUpperCase()}
                    </Badge>
                  ))}
                </p>
                <p className="text-xs text-gray-400">
                  Languages: {profile.languages?.length ? profile.languages.map(languageName).join(', ') : 'General setting'}
                  {profile.upgradeAllowed && ' · Upgrades allowed'}
                </p>
                <div className="mt-auto flex justify-end gap-2">
                  <Button variant="secondary" size="sm" onClick={() => setEditing(profile)}>
                    Edit
                  </Button>
                  <Button variant="danger" size="sm" onClick={() => setRemoving(profile)}>
                    Delete
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Loadable>

      <Modal open={!!editing} onClose={() => setEditing(undefined)} title={editing?.id ? 'Edit profile' : 'Add profile'} size="lg">
        {editing && <ProfileForm initial={editing} onDone={() => setEditing(undefined)} />}
      </Modal>
      <ConfirmDialog
        open={!!removing}
        title="Delete profile"
        message={`Delete the profile "${removing?.name ?? ''}"?`}
        confirmLabel="Delete"
        loading={!!busy}
        onClose={() => setRemoving(undefined)}
        onConfirm={async () => {
          if (removing && (await run('delete', () => api.del(`settings/quality-profiles/${removing.id}`), 'Profile deleted'))) setRemoving(undefined)
        }}
      />
    </section>
  )
}

function ProfileForm({ initial, onDone }: { initial: QualityProfile; onDone: () => void }) {
  const [value, setValue] = useState(initial)
  const set = (patch: Partial<QualityProfile>) => setValue((v) => ({ ...v, ...patch }))
  const { busy, run } = useAction()
  const { formats } = value

  function setFormats(next: string[]) {
    set({ formats: next, cutoffFormat: next.includes(value.cutoffFormat) ? value.cutoffFormat : (next[0] ?? '') })
  }

  function move(index: number, by: number) {
    const next = [...formats]
    ;[next[index], next[index + by]] = [next[index + by], next[index]]
    setFormats(next)
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    const call = () => (value.id ? api.put(`settings/quality-profiles/${value.id}`, value) : api.post('settings/quality-profiles', value))
    if (await run('save', call, 'Profile saved')) onDone()
  }

  const number = (label: string, key: 'minBitrateKbps' | 'minSizeMb' | 'maxSizeMb') => (
    <label className="block">
      <span className="mb-1 block">{label}</span>
      <TextInput type="number" min={0} value={value[key]} onChange={(e) => set({ [key]: Number(e.target.value) })} />
    </label>
  )

  return (
    <form onSubmit={submit} className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <label className="block">
          <span className="mb-1 block">Name</span>
          <TextInput required value={value.name} onChange={(e) => set({ name: e.target.value })} />
        </label>
        <label className="block">
          <span className="mb-1 block">Media type</span>
          <Select
            className="w-full"
            value={value.mediaType}
            disabled={!!value.id}
            onChange={(e) => {
              const mediaType = e.target.value as MediaType
              const first = FORMATS[mediaType][0]
              set({ mediaType, formats: [first], cutoffFormat: first })
            }}
          >
            {MEDIA_TYPES.map((type) => (
              <option key={type} value={type}>
                {MEDIA_LABELS[type]}
              </option>
            ))}
          </Select>
        </label>
      </div>

      <fieldset>
        <legend className="mb-1">Allowed formats, best first</legend>
        <ol className="divide-y divide-gray-700 rounded-lg border border-gray-700">
          {formats.map((format, i) => (
            <li key={format} className="flex items-center gap-1 px-3 py-1">
              <span className="flex-1 font-medium text-gray-100">{format.toUpperCase()}</span>
              <Button variant="ghost" size="sm" aria-label={`Move ${format} up`} disabled={i === 0} onClick={() => move(i, -1)}>
                <ArrowUpIcon />
              </Button>
              <Button variant="ghost" size="sm" aria-label={`Move ${format} down`} disabled={i === formats.length - 1} onClick={() => move(i, 1)}>
                <ArrowDownIcon />
              </Button>
              <Button variant="ghost" size="sm" aria-label={`Remove ${format}`} disabled={formats.length === 1} onClick={() => setFormats(formats.filter((f) => f !== format))}>
                <XMarkIcon />
              </Button>
            </li>
          ))}
        </ol>
        <div className="mt-2 flex flex-wrap gap-2">
          {FORMATS[value.mediaType]
            .filter((f) => !formats.includes(f))
            .map((format) => (
              <Button key={format} variant="secondary" size="sm" onClick={() => setFormats([...formats, format])}>
                <PlusIcon />
                {format.toUpperCase()}
              </Button>
            ))}
        </div>
      </fieldset>

      <div className="grid gap-4 sm:grid-cols-2">
        <label className="block">
          <span className="mb-1 block">Upgrade until (cutoff)</span>
          <Select className="w-full" value={value.cutoffFormat} onChange={(e) => set({ cutoffFormat: e.target.value })}>
            {formats.map((format) => (
              <option key={format} value={format}>
                {format.toUpperCase()}
              </option>
            ))}
          </Select>
        </label>
        {value.mediaType === 'audiobook' && number('Minimum bitrate (kbps)', 'minBitrateKbps')}
        {number('Minimum size (MB, 0 = none)', 'minSizeMb')}
        {number('Maximum size (MB, 0 = none)', 'maxSizeMb')}
      </div>

      <div>
        <p className="mb-1">Languages (none selected = general setting)</p>
        <LanguagePicker value={value.languages ?? []} onChange={(languages) => set({ languages })} />
      </div>

      <div className="grid gap-2 sm:grid-cols-3">
        {value.mediaType === 'audiobook' && <Checkbox label="Reject abridged" checked={value.rejectAbridged} onChange={(e) => set({ rejectAbridged: e.target.checked })} />}
        <Checkbox label="Allow upgrades" checked={value.upgradeAllowed} onChange={(e) => set({ upgradeAllowed: e.target.checked })} />
        <Checkbox label="Default profile" checked={value.isDefault} onChange={(e) => set({ isDefault: e.target.checked })} />
      </div>

      <div className="flex justify-end gap-2">
        <Button variant="secondary" onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" loading={!!busy}>
          Save
        </Button>
      </div>
    </form>
  )
}
