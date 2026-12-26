import { XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { useIndexers, useProwlarrSettings } from '../../../api/hooks'
import type { Indexer } from '../../../api/types'
import { CATEGORY_NAMES, categoryColor } from '../../../components/admin/categories'
import { Field } from '../../../components/admin/Field'
import { Services } from '../../../components/admin/Services'
import { Badge } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { Checkbox, Select, TextInput } from '../../../components/ui/form'

const NEW_INDEXER: Indexer = {
  id: 0,
  name: '',
  kind: 'prowlarr',
  baseUrl: '',
  apiKey: '',
  categories: [7000, 7020, 3030],
  enabled: true,
  priority: 25,
}

export function IndexersPage() {
  const { data, error } = useIndexers()
  const prowlarr = useProwlarrSettings().data
  return (
    <>
      {prowlarr && (!prowlarr.url || !prowlarr.apiKey) && (
        <p className="mt-6 rounded-xl border border-indigo-500 bg-indigo-600/20 p-4 text-sm text-gray-200">
          Tip:{' '}
          <Link to="/settings/prowlarr" className="text-indigo-300 underline hover:text-white">
            connect Prowlarr
          </Link>{' '}
          to import indexers automatically
        </p>
      )}
      <Services<Indexer>
        title="Indexers"
        noun="indexer"
        path="settings/indexers"
        data={data}
        error={error}
        empty={NEW_INDEXER}
        summary={(indexer) => indexer.baseUrl}
        protocol={(indexer) => (indexer.kind === 'newznab' ? 'usenet' : 'torrent')}
        managed={(indexer) =>
          indexer.managedBy === 'prowlarr'
            ? {
                badge: 'Prowlarr',
                note: 'Managed by Prowlarr — change it in Prowlarr',
                fields: (value, set) => (
                  <>
                    <PriorityField value={value.priority} onChange={(priority) => set({ priority })} />
                    <Checkbox className="sm:self-center" label="Enabled" checked={value.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
                  </>
                ),
              }
            : undefined
        }
        fields={(value, set) => (
          <>
            <Field label="Type">
              <Select className="w-full" value={value.kind} onChange={(e) => set({ kind: e.target.value as Indexer['kind'] })}>
                <option value="prowlarr">Prowlarr</option>
                <option value="torznab">Torznab</option>
                <option value="newznab">Newznab</option>
              </Select>
            </Field>
            <Field label="Name">
              <TextInput required value={value.name} onChange={(e) => set({ name: e.target.value })} />
            </Field>
            <Field label="Base URL" className="sm:col-span-2">
              <TextInput type="url" required placeholder={value.kind === 'prowlarr' ? 'http://localhost:9696' : 'https://indexer.example.com/api'} value={value.baseUrl} onChange={(e) => set({ baseUrl: e.target.value })} />
            </Field>
            <Field label="API key">
              <TextInput type="password" autoComplete="new-password" value={value.apiKey} onChange={(e) => set({ apiKey: e.target.value })} />
            </Field>
            <PriorityField value={value.priority} onChange={(priority) => set({ priority })} />
            <div className="sm:col-span-2">
              <Categories value={value.categories ?? []} onChange={(categories) => set({ categories })} />
            </div>
            <Checkbox label="Enabled" checked={value.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
          </>
        )}
      />
    </>
  )
}

function PriorityField({ value, onChange }: { value: number; onChange: (value: number) => void }) {
  return (
    <Field label="Priority" hint="Lower is preferred.">
      <TextInput type="number" min={1} value={value} onChange={(e) => onChange(Number(e.target.value))} />
    </Field>
  )
}

function Categories({ value, onChange }: { value: number[]; onChange: (value: number[]) => void }) {
  const [text, setText] = useState('')

  function add() {
    const category = Number(text)
    if (Number.isInteger(category) && category > 0 && !value.includes(category)) onChange([...value, category])
    setText('')
  }

  return (
    <div>
      <p className="mb-1 font-medium text-gray-200">Categories</p>
      <div className="flex flex-wrap items-center gap-2">
        {value.map((category) => (
          <Badge key={category} color={categoryColor(category)}>
            {category} {CATEGORY_NAMES[category]}
            <button type="button" aria-label={`Remove category ${category}`} onClick={() => onChange(value.filter((c) => c !== category))}>
              <XMarkIcon className="size-3.5" />
            </button>
          </Badge>
        ))}
        <TextInput
          aria-label="Add category"
          inputMode="numeric"
          placeholder="Category number"
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              add()
            }
          }}
          className="max-w-40"
        />
        <Button variant="secondary" size="sm" onClick={add} disabled={!text}>
          Add
        </Button>
      </div>
      <p className="mt-1 text-xs text-gray-400">Defaults: 7000 and 7020 for ebooks, 3030 for audiobooks.</p>
    </div>
  )
}
