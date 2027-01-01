import { XMarkIcon } from '@heroicons/react/24/outline'
import { useState } from 'react'
import { Link } from 'react-router'
import { useDownloadClients, useIndexers, useProwlarrSettings } from '../../../api/hooks'
import type { Indexer, IRCAuth, IRCSource, Protocol } from '../../../api/types'
import { CATEGORY_NAMES, categoryColor } from '../../../components/admin/categories'
import { clientProtocol } from '../../../components/admin/clientProtocol'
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
  downloadClientId: 0,
}

/** The conventional ports, matching the server's defaults. */
const IRC_PORT = { tls: 6697, plain: 6667 }

const NEW_IRC: IRCSource = {
  server: '',
  port: IRC_PORT.tls,
  tls: true,
  tlsSkipVerify: false,
  nick: '',
  auth: 'none',
  account: '',
  password: '',
  serverPassword: '',
  channel: '',
  channelKey: '',
  searchBot: 'search',
  searchDelay: 15,
}

const CLIENT_PROTOCOLS: Record<Indexer['kind'], Protocol[]> = {
  prowlarr: ['torrent', 'usenet'],
  torznab: ['torrent'],
  newznab: ['usenet'],
  irc: ['irc'],
}

/** The changes that come with picking another indexer type. */
function switchKind(value: Indexer, kind: Indexer['kind']): Partial<Indexer> {
  const compatible = CLIENT_PROTOCOLS[kind].some((protocol) => CLIENT_PROTOCOLS[value.kind].includes(protocol))
  return {
    kind,
    ...(!compatible && { downloadClientId: 0 }),
    ...(kind === 'irc' && { irc: value.irc ?? NEW_IRC, categories: [7000, 7020] }),
    // An IRC indexer's address is derived by the server, not a base URL to keep.
    ...(value.kind === 'irc' && { baseUrl: '' }),
  }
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
        summary={(indexer) => (indexer.irc ? `${indexer.irc.server} · ${indexer.irc.channel}` : indexer.baseUrl)}
        protocol={(indexer) => CLIENT_PROTOCOLS[indexer.kind][0]}
        managed={(indexer) =>
          indexer.managedBy === 'prowlarr'
            ? {
                badge: 'Prowlarr',
                note: 'Managed by Prowlarr — change it in Prowlarr',
                fields: (value, set) => (
                  <>
                    <PriorityField value={value.priority} onChange={(priority) => set({ priority })} />
                    <DownloadClientField indexer={value} onChange={(downloadClientId) => set({ downloadClientId })} />
                    <Checkbox className="sm:self-center" label="Enabled" checked={value.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
                  </>
                ),
              }
            : undefined
        }
        fields={(value, set) => (
          <>
            <Field label="Type">
              <Select className="w-full" value={value.kind} onChange={(e) => set(switchKind(value, e.target.value as Indexer['kind']))}>
                <option value="prowlarr">Prowlarr</option>
                <option value="torznab">Torznab</option>
                <option value="newznab">Newznab</option>
                <option value="irc">IRC</option>
              </Select>
            </Field>
            <Field label="Name">
              <TextInput required value={value.name} onChange={(e) => set({ name: e.target.value })} />
            </Field>
            {value.kind === 'irc' ? (
              value.irc && <IRCFields value={value.irc} isNew={!value.id} onChange={(irc) => set({ irc })} />
            ) : (
              <>
                <Field label="Base URL" className="sm:col-span-2">
                  <TextInput type="url" required placeholder={value.kind === 'prowlarr' ? 'http://localhost:9696' : 'https://indexer.example.com/api'} value={value.baseUrl} onChange={(e) => set({ baseUrl: e.target.value })} />
                </Field>
                <Field label="API key">
                  <TextInput type="password" autoComplete="new-password" value={value.apiKey} onChange={(e) => set({ apiKey: e.target.value })} />
                </Field>
              </>
            )}
            <PriorityField value={value.priority} onChange={(priority) => set({ priority })} />
            <DownloadClientField indexer={value} onChange={(downloadClientId) => set({ downloadClientId })} />
            <div className="sm:col-span-2">
              {value.kind === 'irc' ? (
                <IRCMedia value={value.categories ?? []} onChange={(categories) => set({ categories })} />
              ) : (
                <Categories value={value.categories ?? []} onChange={(categories) => set({ categories })} />
              )}
            </div>
            <Checkbox label="Enabled" checked={value.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
          </>
        )}
      />
    </>
  )
}

function IRCFields({ value, isNew, onChange }: { value: IRCSource; isNew: boolean; onChange: (value: IRCSource) => void }) {
  const set = (patch: Partial<IRCSource>) => onChange({ ...value, ...patch })
  return (
    <>
      <Field label="Server">
        <TextInput required placeholder="irc.example.net" value={value.server} onChange={(e) => set({ server: e.target.value })} />
      </Field>
      <Field label="Port">
        <TextInput type="number" required min={1} max={65535} value={value.port} onChange={(e) => set({ port: Number(e.target.value) })} />
      </Field>
      <Checkbox
        className="sm:col-span-2"
        label="Use TLS"
        checked={value.tls}
        onChange={(e) => {
          const tls = e.target.checked
          // Follow the conventional port unless another one was entered.
          const [previous, next] = tls ? [IRC_PORT.plain, IRC_PORT.tls] : [IRC_PORT.tls, IRC_PORT.plain]
          set({ tls, tlsSkipVerify: tls && value.tlsSkipVerify, port: value.port === previous ? next : value.port })
        }}
      />
      {value.tls && (
        <Checkbox
          className="sm:col-span-2"
          label="Skip certificate check"
          description="For networks with self-signed certificates. The connection stays encrypted, but Bookarr cannot tell it is talking to the real server."
          checked={value.tlsSkipVerify}
          onChange={(e) => set({ tlsSkipVerify: e.target.checked })}
        />
      )}
      <Field label="Nick" hint={isNew ? 'Empty picks a random one.' : undefined}>
        <TextInput required={!isNew} autoComplete="off" value={value.nick} onChange={(e) => set({ nick: e.target.value })} />
      </Field>
      <Field label="Authentication">
        <Select className="w-full" value={value.auth} onChange={(e) => set({ auth: e.target.value as IRCAuth })}>
          <option value="none">None</option>
          <option value="nickserv">NickServ</option>
          <option value="sasl">SASL</option>
        </Select>
      </Field>
      {value.auth !== 'none' && (
        <>
          <Field label="Account" hint="Empty uses the nick.">
            <TextInput autoComplete="off" value={value.account} onChange={(e) => set({ account: e.target.value })} />
          </Field>
          <Field label="Password">
            <TextInput type="password" required autoComplete="new-password" value={value.password} onChange={(e) => set({ password: e.target.value })} />
          </Field>
        </>
      )}
      <Field label="Server password" hint="Only if the server asks for one." className="sm:col-span-2">
        <TextInput type="password" autoComplete="new-password" value={value.serverPassword} onChange={(e) => set({ serverPassword: e.target.value })} />
      </Field>
      <Field label="Channel">
        <TextInput required placeholder="#books" value={value.channel} onChange={(e) => set({ channel: e.target.value })} />
      </Field>
      <Field label="Channel key" hint="Only for a keyed channel.">
        <TextInput type="password" autoComplete="new-password" value={value.channelKey} onChange={(e) => set({ channelKey: e.target.value })} />
      </Field>
      <Field label="Search bot" hint="Searches are sent as @bot followed by the query.">
        <TextInput required value={value.searchBot} onChange={(e) => set({ searchBot: e.target.value })} />
      </Field>
      <Field label="Search delay" hint="Seconds between searches.">
        <TextInput type="number" required min={10} max={600} value={value.searchDelay} onChange={(e) => set({ searchDelay: Number(e.target.value) })} />
      </Field>
    </>
  )
}

function DownloadClientField({ indexer, onChange }: { indexer: Indexer; onChange: (id: number) => void }) {
  const clients = useDownloadClients().data
  const protocols = CLIENT_PROTOCOLS[indexer.kind]
  const required = indexer.downloadClientId
  // A required client stays listed when it cannot take these releases or is gone, so it never reads as "Any".
  const deleted = required !== 0 && clients !== undefined && !clients.some((client) => client.id === required)
  return (
    <Field label="Download client" hint="Releases from this indexer are sent to it.">
      <Select className="w-full" value={indexer.downloadClientId} onChange={(e) => onChange(Number(e.target.value))}>
        <option value={0}>Any</option>
        {clients
          ?.filter((client) => client.id === required || protocols.includes(clientProtocol(client.kind)))
          .map((client) => (
            <option key={client.id} value={client.id}>
              {client.name}
              {!protocols.includes(clientProtocol(client.kind)) ? ' (incompatible)' : !client.enabled && ' (disabled)'}
            </option>
          ))}
        {deleted && <option value={required}>Deleted client</option>}
      </Select>
    </Field>
  )
}

function PriorityField({ value, onChange }: { value: number; onChange: (value: number) => void }) {
  return (
    <Field label="Priority" hint="Lower is preferred.">
      <TextInput type="number" min={1} value={value} onChange={(e) => onChange(Number(e.target.value))} />
    </Field>
  )
}

/** What an IRC channel is searched for. It is stored as categories, which the bot never sees. */
function IRCMedia({ value, onChange }: { value: number[]; onChange: (value: number[]) => void }) {
  const isEbook = (category: number) => category >= 7000 && category < 8000
  const ebooks = value.some(isEbook)
  const audiobooks = value.includes(3030)
  // At least one: the server reads no categories as ebooks.
  const none = !ebooks && !audiobooks
  return (
    <fieldset>
      <legend className="mb-1 font-medium text-gray-200">Search for</legend>
      <div className="flex flex-wrap gap-6">
        <Checkbox
          label="Ebooks"
          required={none}
          checked={ebooks}
          onChange={(e) => onChange(e.target.checked ? [...value, 7000, 7020] : value.filter((c) => !isEbook(c)))}
        />
        <Checkbox
          label="Audiobooks"
          required={none}
          checked={audiobooks}
          onChange={(e) => onChange(e.target.checked ? [...value, 3030] : value.filter((c) => c !== 3030))}
        />
      </div>
    </fieldset>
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
