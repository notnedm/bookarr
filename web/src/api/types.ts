// Mirrors internal/model/model.go. Timestamps are RFC 3339 strings.

export type MediaType = 'ebook' | 'audiobook'

export const MEDIA_TYPES: readonly MediaType[] = ['ebook', 'audiobook']

export const MEDIA_LABELS: Record<MediaType, string> = { ebook: 'Ebook', audiobook: 'Audiobook' }

export type Protocol = 'torrent' | 'usenet' | 'irc'

export interface AuthorRef {
  foreignId?: string
  name: string
}

export interface AudiobookInfo {
  asin?: string
  narrators: string[] | null
  durationSeconds?: number
  coverUrl?: string
  publisher?: string
  releaseDate?: string
  language?: string
  abridged?: boolean
}

export interface Work {
  foreignId: string
  title: string
  subtitle?: string
  description?: string
  authors: AuthorRef[] | null
  coverUrl?: string
  language?: string
  publishedDate?: string
  publisher?: string
  pageCount?: number
  series?: string
  seriesPosition?: string
  /** "hc:series:<id>" | "audible:series:<asin>" | "name:<series>|<surname>" */
  seriesForeignId?: string
  /** Parts of an omnibus / box set edition, in order. */
  collection?: WorkRef[]
  isbn10?: string
  isbn13?: string
  genres?: string[]
  rating?: number
  ratingCount?: number
  openLibraryId?: string
  googleId?: string
  hardcoverId?: string
  audiobook?: AudiobookInfo
  /** Kept off the Discover home page by default (§20.5). */
  sensitive?: boolean
}

/** The provider records a work was viewed as, so the server resolves the same one. */
export interface ProviderIDs {
  openLibraryId?: string
  hardcoverId?: string
  googleId?: string
  asin?: string
}

export interface AuthorDetail {
  foreignId: string
  name: string
  bio?: string
  imageUrl?: string
  birthDate?: string
  deathDate?: string
  works: BookDTO[]
}

export interface Release {
  guid: string
  title: string
  indexer: string
  indexerId: number
  downloadUrl?: string
  magnetUrl?: string
  infoUrl?: string
  size: number
  seeders: number
  leechers: number
  protocol: Protocol
  publishDate: string
  categories?: number[]
  /** IRC nick that serves the file; IRC releases only. */
  bot?: string
}

export const Permission = {
  Admin: 1,
  ManageSettings: 2,
  ManageUsers: 4,
  ManageRequests: 8,
  Request: 16,
  AutoApprove: 32,
  Download: 64,
  ManageLibrary: 128,
} as const

/** Reports whether the user holds perm; admin implies every permission. */
export function hasPermission(user: Pick<UserDTO, 'permissions'>, perm: number): boolean {
  return (user.permissions & Permission.Admin) !== 0 || (user.permissions & perm) === perm
}

export type MediaStatus = 'unknown' | 'pending' | 'processing' | 'available' | 'declined'

export interface MediaFileDTO {
  id: number
  name: string
  relativePath: string
  size: number
  format: string
  bitrateKbps?: number
  addedAt: string
}

export interface MediaInfoDTO {
  mediaId?: number
  status: MediaStatus
  monitored: boolean
  requestId?: number
  downloadProgress?: number
  qualityProfileId?: number
  rootFolderId?: number
  path?: string
  sizeOnDisk?: number
  files: MediaFileDTO[] | null
  /** Ebooks with files only. */
  kindle?: KindleInfo
}

export interface KindleInfo {
  compatible: boolean
  convertible: boolean
  /** A conversion is queued or running. */
  converting: boolean
  /** Configured conversion target. */
  format: string
  error?: string
  conversionId?: number
  /** 1-based while queued. */
  queuePosition?: number
  /** 0..1 while running. */
  progress?: number
}

export interface WorkRef {
  foreignId: string
  title: string
  position?: string
  coverUrl?: string
}

export interface SeriesStats {
  total: number
  available: number
  missing: number
}

export interface SeriesBookDTO extends BookDTO {
  /** Left out of series searches, requests and progress. */
  excluded?: boolean
}

export interface SeriesDTO {
  id?: number
  foreignId: string
  name: string
  description?: string
  authors: AuthorRef[] | null
  coverUrl?: string
  books: SeriesBookDTO[]
  /** Excluded books are not counted. */
  stats: Partial<Record<MediaType, SeriesStats>>
}

export interface PackBook {
  bookId: number
  mediaId: number
  title: string
  position?: string
}

export type ConversionStatus = 'queued' | 'running' | 'completed' | 'failed'

export interface ConversionDTO {
  id: number
  bookId: number
  mediaId: number
  bookTitle: string
  coverUrl?: string
  format: string
  status: ConversionStatus
  queuePosition?: number
  progress: number
  error?: string
  fileId?: number
  requestedBy?: UserDTO
  createdAt: string
  finishedAt?: string
}

export interface NotificationDTO {
  id: number
  type: 'conversion.completed' | 'conversion.failed' | 'request.approved' | 'request.declined' | 'request.available' | string
  title: string
  body?: string
  /** SPA path. */
  link?: string
  read: boolean
  createdAt: string
}

/** Server-sent event types on GET api/v1/events. */
export type LiveEventType =
  | 'conversion.queued'
  | 'conversion.progress'
  | 'conversion.completed'
  | 'conversion.failed'
  | 'notification'
  | 'request.updated'
  | 'download.updated'

export interface BookDTO extends Work {
  id?: number
  /** The signed-in user's shelf state. */
  shelf?: ShelfEntry
  media: Record<MediaType, MediaInfoDTO>
  addedAt?: string
  /** Book pages only: who hid it from browsing (§20.5). */
  hidden?: 'me' | 'everyone'
}

export type AuthMethod = 'plex' | 'local' | 'oidc'

export interface AuthStatus {
  /** Default sign-in method, shown first. */
  method: AuthMethod
  /** Enabled methods, including method. */
  methods: AuthMethod[]
  oidcProviderName: string
  oidcAutoRedirect: boolean
  /** No users exist and the default method is local: onboarding creates the owner. */
  setupRequired: boolean
}

export interface UserDTO {
  id: number
  authProvider: AuthMethod
  plexId?: number
  username: string
  email?: string
  avatar?: string
  permissions: number
  isOwner: boolean
  requestCount: number
  createdAt: string
  /** Absent = never. */
  lastLoginAt?: string
  lastSeenAt?: string
}

export type RequestStatus = 'pending' | 'approved' | 'declined' | 'available' | 'failed'

export interface RequestDTO {
  id: number
  mediaType: MediaType
  status: RequestStatus
  note?: string
  /** Ebook: queue a Kindle conversion once imported. */
  kindle?: boolean
  book: BookDTO
  requestedBy: UserDTO
  modifiedBy?: UserDTO
  createdAt: string
  updatedAt: string
}

export type DownloadStatus =
  | 'queued'
  | 'downloading'
  | 'paused'
  | 'completed'
  | 'importing'
  | 'imported'
  | 'failed'
  | 'importBlocked'

export interface DownloadDTO {
  id: number
  bookId: number
  mediaId: number
  mediaType: MediaType
  bookTitle: string
  /** Set for packs (more than one book). */
  books?: PackBook[]
  coverUrl?: string
  title: string
  indexer: string
  /** The release's page on its indexer (§20.4). */
  infoUrl?: string
  downloadClient: string
  protocol: Protocol
  size: number
  status: DownloadStatus
  progress: number
  etaSeconds?: number
  error?: string
  /** What a queued download waits for, such as its place in an IRC bot's queue. */
  message?: string
  addedAt: string
}

/** One line of a streamed release search: every result so far, best first. */
export interface ReleaseProgress {
  releases: ReleaseDTO[]
  done?: boolean
  error?: string
}

export interface ReleaseDTO extends Release {
  format?: string
  bitrateKbps?: number
  languages: string[] | null
  accepted: boolean
  rejections: string[] | null
  score: number
  isPack?: boolean
  books?: PackBook[]
}

export interface HistoryDTO {
  id: number
  bookId?: number
  bookTitle?: string
  mediaType?: MediaType
  event: string
  sourceTitle?: string
  data?: Record<string, unknown>
  user?: UserDTO
  createdAt: string
}

export interface Page<T> {
  results: T[]
  total: number
}

export interface StatusResponse {
  version: string
  commit: string
  initialized: boolean
  appTitle: string
  plexConfigured: boolean
  languages?: string[]
  auth: AuthStatus
}

// --- Admin --------------------------------------------------------------

/** Settings sections list the fields fixed by BOOKARR__<SECTION>__<FIELD>. */
export interface EnvManaged {
  /** Read only: present on GET. */
  envManaged?: string[]
}

export interface GeneralSettings extends EnvManaged {
  appTitle: string
  applicationUrl: string
  languages: string[]
  defaultPermissions: number
  newPlexUserAccess: boolean
  hideAvailable: boolean
  /** Keeps sensitive books off the Discover home page (§20.5). */
  hideSensitive: boolean
  /** Read only: masked, for admins; the key itself is at settings/general/api-key. */
  apiKey?: string
  /** Read only: the API key is fixed by BOOKARR__AUTH__APIKEY. */
  apiKeyEnvManaged?: boolean
}

export interface MediaManagementSettings extends EnvManaged {
  ebookFolder: string
  ebookFile: string
  audiobookFolder: string
  audiobookFile: string
  importMode: 'hardlink' | 'copy' | 'move'
  renameFiles: boolean
  deleteEmptyFolders: boolean
  fileChmod: string
  folderChmod: string
}

export interface ConversionSettings extends EnvManaged {
  enabled: boolean
  ebookConvertPath: string
  kindleFormat: 'azw3' | 'mobi'
  /** Read only: present on GET, empty when calibre is not found. */
  detectedPath?: string
  version?: string
}

export interface MetadataSettings extends EnvManaged {
  enableOpenLibrary: boolean
  enableGoogleBooks: boolean
  enableHardcover: boolean
  enableAudible: boolean
  enableGoodreads: boolean
  googleBooksApiKey: string
  hardcoverApiKey: string
  goodreadsApiKey: string
  goodreadsUrl: string
  audibleRegion: string
}

export interface AcquisitionSettings extends EnvManaged {
  searchOnApprove: boolean
  searchOnAdd: boolean
  missingSearchHours: number
  queuePollSeconds: number
  minSeeders: number
  retryFailed: boolean
}

export interface PlexSettings extends EnvManaged {
  machineId: string
  serverName: string
}

export interface ProwlarrSettings extends EnvManaged {
  url: string
  apiKey: string
  syncEnabled: boolean
  syncIntervalMinutes: number
  /** Prowlarr tag labels; empty syncs every eligible indexer. */
  tags: string[] | null
  includeUsenet: boolean
}

/** One indexer as configured in Prowlarr, with its sync state. */
export interface ProwlarrIndexer {
  id: number
  name: string
  protocol: Protocol
  privacy: 'public' | 'semiPrivate' | 'private'
  enabled: boolean
  tags: string[] | null
  bookCategories: number[] | null
  eligible: boolean
  reason?: string
  bookarrIndexerId?: number
}

export interface ProwlarrSyncResult {
  added: number
  updated: number
  removed: number
  skipped: number
}

export interface PlexServer {
  name: string
  machineId: string
  owned: boolean
}

export type IRCAuth = 'none' | 'nickserv' | 'sasl'

/** How an IRC indexer reaches its channel (§23). Secrets come back masked. */
export interface IRCSource {
  server: string
  port: number
  tls: boolean
  /** Accept any server certificate; only applies with TLS. */
  tlsSkipVerify: boolean
  nick: string
  auth: IRCAuth
  /** NickServ or SASL account; empty means the nick. */
  account: string
  password: string
  serverPassword: string
  channel: string
  channelKey: string
  /** Searches are sent as "@<searchBot> <query>". */
  searchBot: string
  /** Seconds between searches, 10-600. */
  searchDelay: number
}

export interface Indexer {
  id: number
  name: string
  kind: 'prowlarr' | 'torznab' | 'newznab' | 'irc'
  /** For IRC indexers: derived, read-only "ircs://server:port/#channel". */
  baseUrl: string
  apiKey: string
  categories: number[] | null
  enabled: boolean
  priority: number
  /** Download client this indexer's releases must use; 0 = any client of the release's protocol. */
  downloadClientId: number
  /** Set for kind "irc" only. */
  irc?: IRCSource
  managedBy?: '' | 'prowlarr'
  prowlarrId?: number
}

export const isUsenetKind = (kind: DownloadClient['kind']) => kind === 'sabnzbd' || kind === 'nzbget'

export interface DownloadClient {
  id: number
  name: string
  /** "irc" is Bookarr's built-in DCC receiver: only name, downloadDir, priority, removeOnImport and enabled apply. */
  kind: 'transmission' | 'qbittorrent' | 'sabnzbd' | 'nzbget' | 'irc'
  host: string
  port: number
  useTls: boolean
  urlBase: string
  username: string
  password: string
  /** SABnzbd only; masked like password. */
  apiKey: string
  /** Torrent label, or usenet category. */
  label: string
  downloadDir: string
  remotePath: string
  localPath: string
  enabled: boolean
  priority: number
  removeOnImport: boolean
  managedBy?: '' | 'env'
  /** <ID> of the BOOKARR__DOWNLOADCLIENTS__<ID>__* block. */
  envKey?: string
}

export interface QualityProfile {
  id: number
  name: string
  mediaType: MediaType
  formats: string[]
  cutoffFormat: string
  minBitrateKbps: number
  languages: string[] | null
  minSizeMb: number
  maxSizeMb: number
  rejectAbridged: boolean
  upgradeAllowed: boolean
  isDefault: boolean
}

export interface RootFolder {
  id: number
  path: string
  mediaType: MediaType
  isDefault: boolean
  freeSpace: number
  accessible: boolean
  managedBy?: '' | 'env'
}

export interface DirectoryListing {
  path: string
  parent: string
  directories: { name: string; path: string }[] | null
}

export interface JobStatus {
  name: string
  displayName: string
  intervalSeconds: number
  lastRun: string | null
  nextRun: string | null
  lastDurationMs: number
  lastError: string
  running: boolean
}

export interface UnmappedFolder {
  path: string
  name: string
  mediaType: MediaType
  files: number
  size: number
  guessTitle: string
  guessAuthor: string
}

export interface BlocklistItem {
  id: number
  bookId: number
  bookTitle: string
  mediaId: number
  mediaType?: MediaType
  sourceTitle: string
  indexer: string
  reason: string
  createdAt: string
  /** The release's page on its indexer, when known. */
  infoUrl?: string
}

export type ShelfStatus = 'want' | 'reading' | 'finished'

export interface ShelfEntry {
  status: ShelfStatus
  mediaType?: MediaType
  /** 1..5; absent = unrated. */
  rating?: number
  addedAt: string
  startedAt?: string
  finishedAt?: string
}

export interface ShelfItemDTO extends ShelfEntry {
  book: BookDTO
}

export interface UnboundCount {
  name: string
  count: number
}

export interface UnboundDTO {
  year: number
  user: UserDTO
  booksFinished: number
  ebooksFinished: number
  audiobooksFinished: number
  pagesRead: number
  minutesListened: number
  booksAddedToShelf: number
  requests: number
  downloads: number
  averageRating?: number
  topAuthors: UnboundCount[] | null
  topGenres: UnboundCount[] | null
  topSeries: UnboundCount[] | null
  /** Books finished per month, January first. */
  monthly: number[]
  firstBook?: ShelfItemDTO
  lastBook?: ShelfItemDTO
  longestBook?: ShelfItemDTO
  favouriteBooks: ShelfItemDTO[] | null
  oldestBook?: ShelfItemDTO
  busiestMonth?: number
  readerPercentile?: number
}

export interface ServerUnboundDTO {
  year: number
  activeReaders: number
  booksFinished: number
  booksAddedToLibrary: number
  requests: number
  downloads: number
  mostRequested: UnboundCount[] | null
  mostDownloaded: UnboundCount[] | null
  topGenres: UnboundCount[] | null
  monthly: number[]
}

export type HiddenScope = 'hidden' | 'sensitive' | 'allowed'

/** A book kept off Discover, or an admin's sensitivity mark (§20.5). */
export interface HiddenBook {
  id: number
  scope: HiddenScope
  foreignId: string
  title: string
  authors: AuthorRef[]
  coverUrl: string
  createdAt: string
}

/** What an upload goes into: a library book, or a book to add (§20.3). */
export type UploadTarget = { bookId: number } | { foreignId: string; providerIds: ProviderIDs }

/** Answer of DELETE library/import/unmapped. */
export interface DeletedFolderDTO {
  deletedFiles: number
  deletedBytes: number
}

/** One Kobo e-reader of the signed-in user. */
export interface KoboDevice {
  id: number
  name: string
  createdAt: string
  lastSyncAt?: string
}

/** Answer of POST kobo/devices. apiEndpoint carries the secret token and is not available again. */
export interface KoboDeviceCreated extends KoboDevice {
  apiEndpoint: string
}
