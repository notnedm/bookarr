import useSWR from 'swr'

/** GET /badges; counts the caller may not see are 0. */
export interface Badges {
  requests: { needsAction: number }
  activity: { needsAction: number; importBlocked: number; failed: number; unmatched: number }
}

export interface UpdateInfo {
  enabled: boolean
  current: string
  latest: string
  updateAvailable: boolean
  releaseUrl: string
  /** Markdown. */
  releaseNotes: string
  publishedAt: string | null
  checkedAt: string | null
  error?: string
}

export interface AboutInfo {
  version: string
  commit: string
  goVersion: string
  os: string
  arch: string
  startedAt: string
  uptimeSeconds: number
  configDir: string
  databaseSizeBytes: number
  timeZone: string
  calibreVersion: string
  authMethods: string[]
  update: UpdateInfo
}

/** Also revalidated by LiveProvider on request and download events. */
export const useBadges = () => useSWR<Badges>('badges', { refreshInterval: 30_000 })

export const useUpdateInfo = (enabled: boolean) =>
  useSWR<UpdateInfo>(enabled ? 'status/update' : null, { refreshInterval: 3_600_000, revalidateOnFocus: false })

export const useAbout = () => useSWR<AboutInfo>('settings/about')

/** "v0.3.0" for releases; "dev" and "edge-…" builds as they are. */
export const versionLabel = (version: string) => (/^\d/.test(version) ? `v${version}` : version)

export const isDevBuild = (version: string) => version === 'dev' || version.startsWith('edge-')
