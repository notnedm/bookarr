import { ArrowTopRightOnSquareIcon } from '@heroicons/react/24/outline'
import type { ReactNode } from 'react'
import { isDevBuild, useAbout, versionLabel, type AboutInfo, type UpdateInfo } from '../../../api/shellHooks'
import { Loadable } from '../../../components/admin/Loadable'
import { Badge } from '../../../components/ui/Badge'
import { formatBytes, formatDate, formatDuration, formatRelativeTime } from '../../../components/ui/format'
import { Table, TBody, Td, Th, Tr } from '../../../components/ui/Table'

const REPOSITORY = 'https://github.com/notnedm/bookarr'
const LINKS = [
  ['GitHub', REPOSITORY],
  ['Documentation', 'https://notnedm.github.io/bookarr/docs/'],
  ['Releases', `${REPOSITORY}/releases`],
  ['Report an issue', `${REPOSITORY}/issues/new/choose`],
] as const

const AUTH_LABELS: Record<string, string> = { local: 'Local accounts', plex: 'Plex', oidc: 'Single sign-on (OIDC)' }

function ExternalLink({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-indigo-400 hover:underline">
      {children}
      <ArrowTopRightOnSquareIcon aria-hidden className="size-4" />
    </a>
  )
}

/** Markdown-lite: headings and bullets keep their shape, the other markup is dropped. */
function ReleaseNotes({ markdown }: { markdown: string }) {
  return (
    <div className="max-h-96 space-y-1 overflow-y-auto text-sm break-words text-gray-300">
      {markdown.split(/\r?\n/).map((raw, i) => {
        const line = raw
          .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
          .replace(/\*\*|`|<!--.*?-->/g, '')
          .trim()
        if (!line) return null
        const heading = /^#{1,6}\s+(.*)/.exec(line)
        if (heading) {
          return (
            <h3 key={i} className="pt-2 font-semibold text-white">
              {heading[1]}
            </h3>
          )
        }
        const bullet = /^[-*]\s+(.*)/.exec(line)
        return bullet ? (
          <p key={i} className="flex gap-2 pl-2">
            <span aria-hidden>•</span>
            <span className="min-w-0">{bullet[1]}</span>
          </p>
        ) : (
          <p key={i}>{line}</p>
        )
      })}
    </div>
  )
}

function UpdateCard({ version, commit, update }: { version: string; commit: string; update: UpdateInfo }) {
  return (
    <div className="space-y-4 rounded-xl bg-gray-800 p-5 ring-1 ring-gray-700">
      <div className="flex flex-wrap items-center gap-3">
        <p className="text-2xl font-bold text-white">Bookarr {versionLabel(version)}</p>
        {commit && <span className="font-mono text-xs text-gray-500">{commit}</span>}
        {isDevBuild(version) ? (
          <Badge>Development build</Badge>
        ) : update.updateAvailable ? (
          <Badge color="amber">Update available</Badge>
        ) : (
          update.latest && <Badge color="green">Up to date</Badge>
        )}
      </div>
      {!update.enabled ? (
        <p className="text-sm text-gray-400">
          Update checks are turned off (<code>BOOKARR__APP__UPDATECHECK</code>).
        </p>
      ) : (
        <>
          {update.error && <p className="text-sm text-red-300">Update check failed: {update.error}</p>}
          {update.latest && (
            <p className="text-sm text-gray-400">
              Latest release: <ExternalLink href={update.releaseUrl}>{versionLabel(update.latest)}</ExternalLink>
              {update.publishedAt && ` · ${formatDate(update.publishedAt)}`}
            </p>
          )}
          {update.releaseNotes && <ReleaseNotes markdown={update.releaseNotes} />}
          {update.checkedAt && <p className="text-xs text-gray-500">Checked {formatRelativeTime(update.checkedAt)}</p>}
        </>
      )}
    </div>
  )
}

function systemRows(about: AboutInfo): [string, ReactNode][] {
  return [
    ['Version', about.version],
    ['Commit', about.commit || 'Unknown'],
    ['Go', about.goVersion],
    ['Platform', `${about.os}/${about.arch}`],
    [
      'Uptime',
      <span key="uptime" title={`Started ${new Date(about.startedAt).toLocaleString()}`}>
        {formatDuration(about.uptimeSeconds)}
      </span>,
    ],
    ['Config directory', <code key="dir">{about.configDir}</code>],
    ['Database size', formatBytes(about.databaseSizeBytes)],
    ['Time zone', about.timeZone],
    ['Calibre', about.calibreVersion || 'Not found'],
    ['Sign-in methods', about.authMethods.map((m) => AUTH_LABELS[m] ?? m).join(', ')],
  ]
}

export function AboutSettingsPage() {
  const { data, error } = useAbout()
  return (
    <section className="space-y-6 py-6">
      <h2 className="text-xl font-bold text-white">About</h2>
      <Loadable data={data} error={error}>
        {(about) => (
          <div className="space-y-6">
            <UpdateCard version={about.version} commit={about.commit} update={about.update} />
            <Table>
              <TBody>
                {systemRows(about).map(([label, value]) => (
                  <Tr key={label}>
                    <Th className="w-48 text-gray-400">{label}</Th>
                    <Td className="break-all">{value}</Td>
                  </Tr>
                ))}
              </TBody>
            </Table>
            <ul className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
              {LINKS.map(([label, href]) => (
                <li key={label}>
                  <ExternalLink href={href}>{label}</ExternalLink>
                </li>
              ))}
            </ul>
          </div>
        )}
      </Loadable>
    </section>
  )
}
