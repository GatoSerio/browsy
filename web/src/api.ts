// Typed client for the Browsy API.

import { tr, trServer } from './lib/i18n'

// clients: what the person may use: the web app and the apps (all), the web app only, or the apps only.
export type Clients = 'all' | 'web' | 'apps'

export type User = {
  id: number
  username: string
  role: 'admin' | 'user'
  totpEnabled: boolean
  clients: Clients
  only: string // the one part they have, without the rest of Browsy; '' = all of it
  showHomes: boolean // an admin's choice to see everyone's home folders
  email: string
  avatar: number // picture version; 0 = none
  expiresAt: number // unix seconds the account stops working; 0 = never
  home?: { disk: string; path: string }
  space?: SpaceUse // their home folder's use
  limits: Effective
  modules: string[] // the optional parts that are on (src/modules)
  backupNotice: boolean // has read that Browsy is not a backup
}

export type SpaceUse = { used: number; limit: number }

// Limits set on a person or a group (as defaults for its members). A field
// left out isn't set there: a person's own value wins, otherwise the most
// generous of their groups', otherwise there's no limit.
export type Limits = {
  quota?: number // bytes; 0 = no limit
  maxFile?: number // bytes; 0 = any
  rateDown?: number // bytes a second; 0 = any
  rateUp?: number
  sharePeople?: boolean
  shareLinks?: boolean
  linkPassword?: boolean
  linkMaxDays?: number // 0 = any
}
export type LimitKey = keyof Limits
// What applies to someone, and where each value came from: '' their own,
// else a group's name; absent: the default.
export type Effective = Required<Limits> & { from: Partial<Record<LimitKey, string>> }
export type LimitsUpdate = { set?: Limits; clear?: LimitKey[] }

export type Access = 'read' | 'write'

// usb / drive: a disk of its own. folder: a folder of the host bind-mounted
// in. network: an NFS / SMB share. Unmounted entries keep their last type.
export type DiskType = 'usb' | 'drive' | 'folder' | 'network' | 'space'

export type Disk = {
  name: string
  mounted: boolean
  type?: DiskType
  source?: string // admins only: device, host folder or share
  totalBytes: number
  freeBytes: number
  usedBytes: number
  readOnly?: boolean // mounted read-only: nobody can write, whatever their access
  access: Access | 'none' // at the top of the disk; none when only some folders are open
  partial?: boolean // only some folders of the disk are open to the user
  top: boolean // listed at the user's top level (whole disks; not the home folders, unless an admin asks)
  health?: HealthSummary
}

// A space: a top-level folder an admin made, inside the folder BROWSY_SPACES names.
export type Space = { name: string; modified: string }
export type SpacesInfo = { enabled: boolean; folder: string; problem?: string; spaces: Space[] }

export type HealthStatus = 'ok' | 'warning' | 'failing' | 'unknown' | 'asleep' | 'unsupported' | 'no-access' | 'offline'

export type HealthSummary = { status: HealthStatus; tempC?: number; asleep: boolean; problems: string[] }

export type SmartAttr = { id: number; name: string; value: number; worst: number; thresh: number; raw: number; rawText: string; whenFailed?: string; watch: boolean }

export type HealthReport = HealthSummary & {
  disk: string
  device?: string
  checkedAt: string
  note?: string
  model?: string
  serial?: string
  firmware?: string
  protocol?: string
  rotational: boolean
  capacity?: number
  passed?: boolean
  powerOnHours?: number
  powerCycles?: number
  lastSelfTest?: string
  selfTestRunning?: string
  hot: boolean
  attrs?: SmartAttr[]
  nvme?: { criticalWarning: number; availableSpare: number; spareThreshold: number; percentUsed: number; mediaErrors: number; unsafeShutdowns: number; dataUnitsWritten: number }
  dataFrom?: string
}

export type HealthPoint = { at: number; status: string; temp: number | null; reallocated: number | null; pending: number | null; uncorrectable: number | null; crc: number | null }

export type UsagePoint = { day: string; used: number; total: number }

export type DiskHealth = { report: HealthReport | null; health: HealthPoint[]; usage: UsagePoint[]; trends?: HealthTrend[]; interval: number }

export type UsageEntry = { name: string; isDir: boolean; size: number; files: number; mtime: number }

export type Usage = {
  path: string
  total: { size: number; files: number; dirs: number }
  children: UsageEntry[]
  others?: UsageEntry
  kinds: { kind: string; size: number; files: number }[]
  indexed: boolean
}

export type DupeCopy = { disk: string; path: string; mtime: number }
export type DupeGroup = { hash: string; size: number; name: string; copies: DupeCopy[] }
export type FolderPair = { a: string; b: string; files: number; bytes: number }
export type DupeScan = {
  id: number
  jobId: string
  disks: string[]
  minSize: number
  status: 'running' | 'done' | 'failed' | 'cancelled'
  startedAt: string
  finishedAt?: string
  hashed: number
  errors: number
  error?: string
}
export type DupeResult = {
  result: { groups: DupeGroup[]; total: number; wasted: number; files: number; folders: FolderPair[]; offset: number; sortedBy: string }
  scan: DupeScan | null
}

export type AutoCheckKind = 'dupes' | 'similar'
export type AutoCheck = {
  kind: AutoCheckKind
  disks: string[]
  minSize: number
  enabled: boolean
  checkedAt?: string
  running: boolean
  pending: boolean
}

export type CompareFileInfo = { size: number; mtime: number; isText: boolean }
export type CompareFile = { a: CompareFileInfo; b: CompareFileInfo; same: boolean; firstDiff: number }
export type CompareItem = { path: string; isDir: boolean; size: number; files: number; mtime: number; sizeB?: number; mtimeB?: number; newer?: 'a' | 'b'; reason?: string }
export type CompareDir = {
  onlyA: CompareItem[]
  onlyB: CompareItem[]
  changed: CompareItem[]
  same: number
  sameBytes: number
  verified: number
  unverified: number
  truncated: boolean
}
export type Side = { disk: string; path: string }

export type AlertSettings = {
  ntfyUrl: string
  ntfyTokenSet?: boolean
  ntfyToken?: string
  telegramChat: string
  telegramTokenSet?: boolean
  telegramToken?: string
  smtpHost: string
  smtpPort: number
  smtpUser: string
  smtpPassSet?: boolean
  smtpPass?: string
  mailFrom: string
  mailTo: string
  tempWarn: number
  usageWarn: number
  usageCrit: number
  channels?: string[]
}

// For a folder, size is everything inside it when sized (from the index).
export type Entry = { name: string; isDir: boolean; size: number; mtime: string; isLink?: boolean; files?: number; sized?: boolean }

// A favorite or a recent file (home page, sidebar).
// The About page (internal/api/about.go and stats.go).
export type AboutInfo = { version: string; built?: string; commit?: string; goVersion: string; platform: string; started: string; module: string; deps: { path: string; version: string }[] }

export type StatRecord = { value: number; at?: number; size?: number }
export type StatRecords = { download: StatRecord; upload: StatRecord; perSecond: StatRecord; concurrent: StatRecord; memory: StatRecord }
export type StatTotals = { requests: number; sent: number; received: number }

export type SystemInfo = {
  host: { kernel: string; arch: string; imageOs?: string; container: boolean; uptime: number }
  cpu: { model: string; cores: number; threads: number; mhz?: number; maxMhz?: number; usage: number; temp?: number; load: number[] }
  memory: { total: number; available: number; cached: number; swapTotal: number; swapFree: number; limit?: number }
  process: { pid: number; rss: number; peakRss: number; threads: number; openFiles: number; cpuSeconds: number; cpu: number; goroutines: number; heap: number; goSys: number; gcRuns: number; gcPauseNs: number; maxProcs: number }
  network: { received: number; sent: number }
  data: { database: number; thumbnails: number; thumbFiles: number; files: number; folders: number; indexed: number; disks: { disk: string; files: number; bytes: number }[]; counts: Record<string, number> }
  traffic: { sinceStart: StatTotals; sinceStartRecords: StatRecords; all: { since: number; totals: StatTotals; records: StatRecords }; now: number }
}

export type PlaceItem = { disk: string; path: string; name: string; isDir: boolean; size: number; mtime: string; action?: 'opened' | 'uploaded' | 'edited'; at: string }

// A folder or disk given to the user, by name or through a group.
// A folder (or file) opened to the person, shown at their top level under name.
export type SharedFolder = {
  disk: string
  path: string
  name: string
  access: 'read' | 'write'
  isDir: boolean
  from: string // the group it came through
  owner?: string // whose home folder it is in
  sharedBy?: string // who shared it ('' when an admin did)
  hidden?: boolean // taken off the top level
}

// A share of something in My files with a person or a group.
export type PeopleShare = { id: number; disk: string; path: string; userId?: number; username?: string; groupId?: number; group?: string; access: 'read' | 'write'; sharedBy: string; byAdmin?: boolean; via?: string }
export type PeopleShareInfo = { shares: PeopleShare[]; canShare?: boolean; maxAccess?: 'read' | 'write'; reason?: string }
export type Person = { id: number; name: string; avatar?: number }

// The network test (Network test page).
export type SpeedRoute = 'cloudflare' | 'tailscale' | 'home' | 'local' | 'internet'
export type SpeedInfo = {
  clientIp: string
  route: SpeedRoute
  proto: string
  secure: boolean
  host: string
  proxied: boolean
  cloudflare?: { ray: string; country: string; colo?: string }
  tailscale?: { login: string; name: string }
  server: { version: string; time: string; hostname?: string }
}
export type SpeedResult = {
  id: number
  user?: string
  createdAt: string
  label: string
  downMbps: number
  upMbps: number
  pingMs: number
  jitterMs: number
  clientIp: string
  route: SpeedRoute
  location: string
  details: Record<string, unknown>
}

// An older version of a file, kept when a save replaced it.
export type FileVersion = { id: string; size: number; mtime: string; created: string; by?: string }

export type Listing = { disk: string; path: string; canWrite: boolean; readOnly?: boolean; passThrough?: boolean; sizesPending?: boolean; entries: Entry[] }

export type JobStatus = 'queued' | 'running' | 'done' | 'failed' | 'cancelled'

export type Job = {
  id: string
  userId: number
  type: string
  title: string
  status: JobStatus
  bytesTotal: number
  bytesDone: number
  filesTotal: number
  filesDone: number
  error?: string
  createdAt: string
  finishedAt?: string
}

export interface TrashSettings {
  keepDays: number // 0: kept until someone deletes them
}

export type TrashItem = {
  id: string
  disk: string
  originalPath: string
  name: string
  isDir: boolean
  size: number
  deletedBy: string
  deletedAt: string
}

export type AdminUser = {
  id: number
  username: string
  role: 'admin' | 'user'
  disabled: boolean
  totpEnabled: boolean
  createdAt: string
  permissions: Record<string, Access> // whole-disk grants
  groups: string[]
  folders: Grant[] // grants on folders inside disks
  home?: string
  clients: Clients
  only: string
  email: string
  limits: Limits // set on them
  effective: Effective // what applies, with their groups'
  expiresAt: number // unix seconds the account stops; 0 = never
  used?: number // what counts toward the space limit
  avatar?: number
  pending: boolean // invited, no password chosen yet
  link?: AccountLink // a live invite, reset or enroll link
  activatedAt: number // unix seconds it was last set up with a link; 0 = never
  activatedIp?: string
}

export type LinkKind = 'invite' | 'reset' | 'enroll'
export type AccountLink = { kind: LinkKind; expiresAt: string; emailedTo?: string; url?: string; qrPng?: string }

export type NewUser = {
  username: string
  password?: string
  role: 'admin' | 'user'
  email?: string
  limits?: Limits
  expiresAt?: number
  clients?: Clients
  only?: string
  invite?: boolean
  sendEmail?: boolean
}

export type CopyJobInput = {
  name: string
  srcDisk: string
  srcPath: string
  dstDisk: string
  dstPath: string
  mode: 'copy' | 'mirror'
  atMinute: number // minutes after midnight
  days: number // bit 0 = Sunday
  verify: boolean
  enabled: boolean
}
export type CopyReport = { copied: number; updated: number; removed: number; same: number; bytes: number; errors?: string[]; errorCount: number; note?: string }
export type CopyJob = CopyJobInput & {
  id: number
  nextRun?: string
  lastStart?: string
  lastEnd?: string
  lastStatus: '' | 'running' | 'ok' | 'partial' | 'failed'
  lastReport?: CopyReport
  running: boolean
  lastCheck?: CopyCheck
  checking: boolean
}

export type GrantAccess = 'none' | Access
export type Grant = { id: number; userId?: number; username?: string; groupId?: number; group?: string; disk: string; path: string; access: GrantAccess; sharedBy?: string }
export type Group = { id: number; name: string; members: number[]; grants: Grant[]; limits: Limits }
export type AccessRow = {
  userId: number
  username: string
  admin: boolean
  access: GrantAccess
  tree: GrantAccess
  through: boolean
  source: '' | 'admin' | 'home' | 'user' | 'group'
  group?: string
  from: string
}

export type AuditEntry = { id: number; ts: string; user: string; action: string; disk: string; path: string; detail: string }

export type Conflict = 'rename' | 'skip' | 'overwrite'

export type Hit = { disk: string; path: string; parent: string; name: string; isDir: boolean; size: number; mtime: string; kind: string; snippet?: string; tags?: string[]; label?: string }

export type SearchResult = { hits: Hit[]; total: number; more: boolean; tookMs: number }

export type SearchParams = {
  q?: string
  tag?: string
  label?: string
  in?: string
  disk?: string
  kind?: string
  minSize?: string
  maxSize?: string
  after?: string
  before?: string
  sort?: string
  limit?: string
  offset?: string
}

export type ScanStatus = {
  disk: string
  status: 'scanning' | 'done' | 'failed'
  startedAt?: string
  finishedAt?: string
  files: number
  dirs: number
  bytes: number
  error?: string
}

export type IndexInfo = {
  disks: ScanStatus[]
  watching: boolean
  watchedFolders: number
  watchLimitReached: boolean
  content: { enabled: boolean; files: number; pending: number }
}

export type AuditPage = { entries: AuditEntry[]; more: boolean; actions: string[] | null }

export type AuditFilter = { user?: string; action?: string; disk?: string; q?: string; from?: string; to?: string }

export type Share = {
  id: number
  token: string
  disk: string
  path: string
  name: string
  isDir: boolean
  hasPassword: boolean
  expiresAt?: string
  downloads: number
  createdAt: string
  revoked: boolean
  expired: boolean
  owner?: string
  url?: string // set when the server has a public address for links
  label?: string // a name given in the Nextcloud apps
  canEdit: boolean // anyone with the link may edit the file, live
  views: number // opened (once per browser every 12 hours)
  lastViewAt?: string
  lastDownloadAt?: string
  notify: boolean // its owner is emailed when it is opened
  module?: string // a link to what this module keeps: path is its name for it, and there is no disk
}

// Behind a password, only needsPassword and unlocked are sent until it is
// entered.
export type PublicShare = {
  name: string
  isDir: boolean
  canEdit?: boolean // an edit link: anyone with it may change the file, live
  owner?: string
  needsPassword: boolean
  unlocked: boolean
  expiresAt?: string
  size?: number
  mtime?: string
  module?: string // which shows it (modules/index.ts)
}

// A logged-in browser, for the list on the Account page.
export type Session = { id: number; device: string; ip: string; created: string; lastSeen: string; current: boolean }

// AI agents that come in with a key, and what they suggest (pages/Suggestions).
export type Agent = { id: number; name: string; areas: string[]; pictures: boolean; createdAt: string; lastUsed?: string }
export type AgentMay = Pick<Agent, 'areas' | 'pictures'> // what it may see
export type Agents = { on: boolean; may: boolean; areas: string[]; agents: Agent[] }
export type Suggestion = { id: number; agent: string; module: string; kind: string; title: string; why: string; createdAt: string; waiting: number; accepted: number; refused: number; undone: number }
export type SuggestedItem = {
  id: number
  key: string // what the module knows it by
  name: string
  by?: string
  disk: string
  path: string
  why?: string
  changes: { field: string; from: string; to: string }[]
  state: 'new' | 'done' | 'no' | 'undone'
  failed?: string
}
export type AppPassword = { id: number; name: string; createdAt: string; lastUsed?: string; scope?: string } // scope: the module it opens, if only one
export type Activation = {
  username: string
  kind: LinkKind
  factorNeeded: boolean
  passkeyHere: boolean // a passkey made at this address would log in
  password: boolean // chosen
  factor: 'passkey' | 'totp' | '' // added
  codes: boolean
  endsAt: string
}

export type Passkey = { id: string; name: string; createdAt: string; lastUsed?: string }

export type OfficeRun = { t: string; b?: boolean; i?: boolean; u?: boolean }
export type OfficeDoc = {
  format: 'docx' | 'xlsx' | 'pptx' | 'odt' | 'ods' | 'odp'
  blocks?: { kind: string; runs?: OfficeRun[]; rows?: string[][] }[]
  sheets?: { name: string; rows: string[][]; truncated: boolean }[]
  slides?: { paragraphs: string[] }[]
  truncated: boolean
}

export type SimilarImage = { disk: string; path: string; size: number; mtime: number; distance: number }
export type SimilarResult = {
  groups: { images: SimilarImage[]; maxDistance: number; bytes: number }[]
  total: number
  images: number
  hashed: number
  unreadable: number
}

// Where a file viewer fetches from: the logged-in API, or a public share.
export type FileSource = {
  raw: (path: string, download?: boolean) => string
  thumb: (path: string, size?: 256 | 600 | 1600) => string
  office: (path: string) => string
  photo: (path: string) => string // EXIF: camera, exposure, where (not on share links)
  tags: (path: string) => string // music: title, artist, album, lyrics
  chapters: (path: string) => string // films and audiobooks
}

export type MusicInfo = {
  title?: string
  artist?: string
  album?: string
  albumArtist?: string
  composer?: string
  genre?: string
  year?: string
  track?: number
  trackTotal?: number
  disc?: number
  discTotal?: number
  comment?: string
  lyrics?: string
  picture?: boolean // has cover art
  duration?: number // seconds
  bitrate?: number // kbit/s
  sampleRate?: number
  channels?: number
  bits?: number
  codec?: string
  trackGain?: number // dB, to sound as loud as others
}

export type PhotoInfo = {
  taken?: string // "2024-05-01T12:30:05", local time where it was taken
  offset?: string
  make?: string
  model?: string
  lens?: string
  focalLength?: number
  focal35?: number
  fNumber?: number
  exposure?: string
  iso?: number
  bias?: number
  flash?: boolean
  width?: number
  height?: number
  orientation?: number
  software?: string
  artist?: string
  copyright?: string
  description?: string
  latitude?: number
  longitude?: number
  altitude?: number
  direction?: number
}

export const diskSource = (disk: string): FileSource => ({
  raw: (path, download) => rawUrl(disk, path, download),
  thumb: (path, size = 256) => thumbUrl(disk, path, size),
  office: (path) => `/api/fs/office?${qs({ disk, path })}`,
  photo: (path) => `/api/fs/photo?${qs({ disk, path })}`,
  tags: (path) => `/api/fs/tags?${qs({ disk, path })}`,
  chapters: (path) => `/api/fs/chapters?${qs({ disk, path })}`,
})

// For a shared file the item itself is the only path, so paths are ignored.
export const shareSource = (token: string, isDir: boolean): FileSource => {
  const b = `/api/s/${encodeURIComponent(token)}`
  const p = (path: string) => (isDir ? path : '')
  return {
    raw: (path, download) => `${b}/raw?${qs({ path: p(path), download: download ? '1' : undefined })}`,
    thumb: (path, size = 256) => `${b}/thumb?${qs({ path: p(path), size: String(size) })}`,
    office: (path) => `${b}/office?${qs({ path: p(path) })}`,
    photo: (path) => `${b}/photo?${qs({ path: p(path) })}`,
    tags: (path) => `${b}/tags?${qs({ path: p(path) })}`,
    chapters: (path) => `${b}/chapters?${qs({ path: p(path) })}`,
  }
}

export const shareZipUrl = (token: string, path: string) => `/api/s/${encodeURIComponent(token)}/zip?${qs({ path })}`

// browsy-mounter, the host's mount helper (admins only).
export type MountMode = 'ro' | 'rw'
export type MountDisk = {
  name: string
  present: boolean
  mounted: boolean
  mode?: MountMode
  fs?: string
  modes: MountMode[]
  noRW?: string // why "writable" is not offered
  wanted: MountMode | 'off'
  other?: string // something else is mounted at its folder
  problem?: string // last automatic mount error
}
export type MountUnknown = { device: string; uuid: string; fs: string; label?: string; size: number; mountedAt?: string; line: string }
export type Mounts = { available: boolean; socket?: string; error?: string; root?: string; disks?: MountDisk[]; unknown?: MountUnknown[] }

export type ArchiveEntry = { name: string; size: number; isDir: boolean; mtime: string }
export type ArchiveListing = { format: { kind: string; name: string }; entries: ArchiveEntry[]; truncated: boolean; files: number; totalSize: number }
export const archiveEntryUrl = (disk: string, path: string, entry: string, download = false) =>
  `/api/archive/raw?${qs({ disk, path, entry, download: download ? '1' : undefined })}`

export type FileStat = {
  name: string
  path: string
  isDir: boolean
  isLink: boolean
  size: number
  mtime: string
  atime?: string
  ctime?: string
  files?: number
  dirs?: number
  complete?: boolean // false: the folder walk was cut short
  counted?: boolean // false: not counted, a folder inside is closed to the user
  archive?: { kind: string; name: string }
}

// Reminders set from a recipe's schedule (allowed: admins, with alerts set up).
export type Reminders = { allowed: boolean; channels: string[]; reminders: { id: number; group: string; at: number; title: string; body: string }[] }

// A text file opened in the editor. etag names this version: a save from
// it is refused if the file changed on disk meanwhile.
export type TextDoc = { content: string; etag: string; mtime: string; canWrite: boolean }

// Live editing (live.ts): everyone in a file, and where their cursor is.
export type LivePerson = { client: string; userId: number; name: string; avatar?: number; canWrite: boolean; guest?: boolean; anchor?: number; head?: number }
export type LiveState = { version: number; rev: number; people: LivePerson[]; status: '' | 'error'; note: string; unsaved: boolean; canWrite: boolean }
export type LiveOpen = LiveState & { session: string; doc: string }
export type LiveUpdate = { clientID: string; changes: unknown }
// reset: the session ended (open the file again); left: this editor left it.
export type LivePull = Partial<LiveState> & { updates?: LiveUpdate[]; reset?: boolean; left?: boolean; closing?: boolean }
// Where live editing talks to: the app's own API, or a share link's, for a
// guest (headers then carry who the guest is).
export type LiveTarget = { base: string; headers?: Record<string, string> }
export const accountLive: LiveTarget = { base: '/api' }
export const linkLive = (token: string, guestToken: string): LiveTarget => ({ base: `/api/s/${encodeURIComponent(token)}`, headers: { 'X-Browsy-Guest': guestToken } })

export class ApiError extends Error {
  status: number
  data: Record<string, unknown>
  constructor(status: number, data: Record<string, unknown>) {
    super(typeof data.error === 'string' ? trServer(data.error) : tr('Request failed ({status})', { status }))
    this.status = status
    this.data = data
  }
}

export async function request<T>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const init: RequestInit = { method, credentials: 'same-origin', headers: { 'X-Browsy': '1', ...headers } }
  if (body instanceof Blob || body instanceof FormData) {
    init.body = body
  } else if (body !== undefined) {
    init.body = JSON.stringify(body)
    ;(init.headers as Record<string, string>)['Content-Type'] = 'application/json'
  }
  const res = await fetch(path, init)
  const text = await res.text()
  let data: Record<string, unknown> = {}
  try {
    data = text ? JSON.parse(text) : {}
  } catch {
    data = { error: text }
  }
  if (!res.ok) throw new ApiError(res.status, data)
  return data as T
}

const get = <T,>(p: string) => request<T>('GET', p)
const post = <T,>(p: string, b?: unknown) => request<T>('POST', p, b ?? {})

export function qs(params: Record<string, string | string[] | undefined>): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined) continue
    for (const x of Array.isArray(v) ? v : [v]) sp.append(k, x)
  }
  return sp.toString()
}

export const rawUrl = (disk: string, path: string, download = false) =>
  `/api/fs/raw?${qs({ disk, path, download: download ? '1' : undefined })}`

export const thumbUrl = (disk: string, path: string, size: 256 | 600 | 1600 = 256) => `/api/thumb?${qs({ disk, path, size: String(size) })}`

export const versionUrl = (disk: string, path: string, id: string, download = false) =>
  `/api/fs/versions/raw?${qs({ disk, path, id, download: download ? '1' : undefined })}`

export const zipUrl = (disk: string, dir: string, names: string[]) => `/api/fs/zip?${qs({ disk, dir, name: names })}`

export const api = {
  setupNeeded: () => get<{ needed: boolean; codeNeeded?: boolean; canReset?: boolean; canMail?: boolean }>('/api/setup'),
  forgotPassword: (username: string) => post<{ message: string }>('/api/auth/forgot', { username }),
  // The token goes in the body, so that it isn't in the logs of a proxy.
  accountLink: (token: string) => post<{ kind: LinkKind; username: string; passkeys?: number }>('/api/account-link/info', { token }),
  useAccountLink: (token: string, password: string, removePasskeys = false) =>
    post<{ username: string; totp: boolean }>('/api/account-link', { token, password, removePasskeys }),
  // The first login, with an invite (pages/Activate.tsx).
  activation: () => get<Activation>('/api/activate'),
  activateStart: (token: string) => post<Activation>('/api/activate/start', { token }),
  activatePassword: (password: string) => post('/api/activate/password', { password }),
  activateTotpSetup: () => post<{ secret: string; qrPng: string }>('/api/activate/totp/setup'),
  activateTotp: (code: string) => post('/api/activate/totp', { code }),
  activatePasskeyBegin: () => post<{ id: string; options: { publicKey: unknown } }>('/api/activate/passkey/begin'),
  activatePasskeyFinish: (id: string, name: string, credential: unknown) => post('/api/activate/passkey/finish', { id, name, credential }),
  activateCodes: () => post<{ codes: string[] }>('/api/activate/codes'),
  activateFinish: () => post('/api/activate/finish'),
  setup: (username: string, password: string, code: string, backupNotice: boolean) => post('/api/setup', { username, password, code, backupNotice }),
  login: (username: string, password: string, code?: string) => post<{ recoveryCode: boolean; recoveryLeft: number }>('/api/auth/login', { username, password, code: code ?? '' }),
  logout: () => post('/api/auth/logout'),
  me: () => get<User>('/api/me'),
  version: () => get<{ ok: boolean; version: string }>('/api/health'),
  about: () => get<AboutInfo>('/api/about'),
  system: () => get<SystemInfo>('/api/admin/system'),
  changePassword: (current: string, next: string, removePasskeys = false) => post('/api/me/password', { current, new: next, removePasskeys }),
  totpSetup: () => post<{ secret: string; url: string; qrPng: string }>('/api/me/totp/setup'),
  totpEnable: (secret: string, code: string) => post('/api/me/totp/enable', { secret, code }),
  totpDisable: (password: string) => post('/api/me/totp/disable', { password }),
  recoveryCodes: () => get<{ left: number }>('/api/me/recovery-codes'),
  newRecoveryCodes: () => post<{ codes: string[] }>('/api/me/recovery-codes'),
  confirmPassword: (password: string) => post('/api/me/confirm', { password }),
  sessions: () => get<Session[]>('/api/me/sessions'),
  endSession: (id: number) => request('DELETE', `/api/me/sessions/${id}`),

  disks: () => get<Disk[]>('/api/disks'),
  favorites: () => get<PlaceItem[]>('/api/favorites'),
  setFavorite: (disk: string, path: string, on: boolean) =>
    on ? request('PUT', '/api/favorites', { disk, path }) : request('DELETE', `/api/favorites?${qs({ disk, path })}`),
  recent: () => get<PlaceItem[]>('/api/recent'),
  recentOpened: (disk: string, path: string) => post('/api/recent', { disk, path }),
  clearRecent: () => request('DELETE', '/api/recent'),
  sharedWithMe: () => get<SharedFolder[]>('/api/shared-with-me'),
  updateShared: (b: { disk: string; path: string; name?: string; hidden?: boolean }) => request('PATCH', '/api/shared-with-me', b),
  acceptBackupNotice: () => post('/api/me/backup-notice'),
  meSettings: (b: { showHomes?: boolean; email?: string }) => request('PATCH', '/api/me/settings', b),
  setMyAvatar: (img: Blob) => request('PUT', '/api/me/avatar', img, { 'Content-Type': img.type }),
  deleteMyAvatar: () => request('DELETE', '/api/me/avatar'),
  speedInfo: () => get<SpeedInfo>('/api/speedtest/info'),
  speedResults: (all = false) => get<SpeedResult[]>(`/api/speedtest/results${all ? '?all=1' : ''}`),
  saveSpeed: (b: { label: string; downMbps: number; upMbps: number; pingMs: number; jitterMs: number; location: string; details: Record<string, unknown> }) =>
    post<{ id: number }>('/api/speedtest/results', b),
  deleteSpeed: (id: number) => request('DELETE', `/api/speedtest/results/${id}`),
  people: (q = '') => get<{ users: Person[]; groups: Person[] }>(`/api/people?${qs({ q })}`),
  peopleShares: (p?: { disk: string; path: string }) => get<PeopleShareInfo>(`/api/people-shares${p ? '?' + qs(p) : ''}`),
  setPeopleShare: (b: { disk: string; path: string; userId?: number; groupId?: number; access: 'read' | 'write' }) => request<{ id: number }>('PUT', '/api/people-shares', b),
  deletePeopleShare: (id: number) => request('DELETE', `/api/people-shares/${id}`),
  versions: (disk: string, path: string) => get<FileVersion[]>(`/api/fs/versions?${qs({ disk, path })}`),
  restoreVersion: (disk: string, path: string, id: string) => post('/api/fs/versions/restore', { disk, path, id }),
  list: (disk: string, path: string) => get<Listing>(`/api/fs/list?${qs({ disk, path })}`),
  mkdir: (disk: string, dir: string, name: string) => post('/api/fs/mkdir', { disk, dir, name }),
  newFile: (disk: string, dir: string, name: string, content = '') => post<{ path: string; etag: string }>('/api/fs/newfile', { disk, dir, name, content }),
  importRecipe: (disk: string, dir: string, url: string, photo: boolean) => post<{ name: string; photo: string; title: string }>('/api/fs/import-recipe', { disk, dir, url, photo }),
  // Recipes: reminders for a schedule's steps, sent through the owner's alerts.
  reminders: () => get<Reminders>('/api/reminders'),
  setReminders: (group: string, items: { at: number; title: string; body: string }[]) => post<{ count: number }>('/api/reminders', { group, items }),
  clearReminders: (group: string) => request('DELETE', `/api/reminders?${qs({ group })}`),
  archiveList: (disk: string, path: string) => get<ArchiveListing>(`/api/archive/list?${qs({ disk, path })}`),
  archiveExtract: (disk: string, path: string, entries: string[] = []) => post<{ folder: string }>('/api/archive/extract', { disk, path, entries }),
  archiveCreate: (disk: string, dir: string, names: string[], format: 'zip' | 'tar.gz', name = '') =>
    post<{ name: string }>('/api/archive/create', { disk, dir, names, format, name }),
  stat: (disk: string, path: string) => get<FileStat>(`/api/fs/stat?${qs({ disk, path })}`),
  checksum: (disk: string, path: string, signal?: AbortSignal) =>
    fetch(`/api/fs/checksum?${qs({ disk, path })}`, { headers: { 'X-Browsy': '1' }, signal }).then(async (r) => {
      const d = await r.json()
      if (!r.ok) throw new ApiError(r.status, d)
      return d as { sha256: string }
    }),
  textGet: (disk: string, path: string) => get<TextDoc>(`/api/fs/text?${qs({ disk, path })}`),
  liveOpen: (disk: string, path: string, client: string) => post<LiveOpen>('/api/live/open', { disk, path, client }),
  // A guest on an edit link joins with a name; guestToken says who they are from then on.
  linkLiveOpen: (token: string, client: string, name: string) =>
    post<LiveOpen & { guestToken: string; name: string }>(`/api/s/${encodeURIComponent(token)}/live/open`, { client, name }),
  livePull: (t: LiveTarget, p: { session: string; client: string; version: number; rev: number }, signal: AbortSignal) =>
    fetch(`${t.base}/live/pull?${qs({ session: p.session, client: p.client, version: String(p.version), rev: String(p.rev) })}`, {
      credentials: 'same-origin',
      headers: { 'X-Browsy': '1', ...t.headers },
      signal,
    }).then(async (r) => {
      const d = await r.json().catch(() => ({}))
      if (!r.ok) throw new ApiError(r.status, d)
      return d as LivePull
    }),
  livePush: (t: LiveTarget, b: { session: string; client: string; version: number; updates: LiveUpdate[]; anchor?: number; head?: number }) =>
    request<{ ok?: boolean; reset?: boolean }>('POST', `${t.base}/live/push`, b, t.headers),
  liveCursor: (t: LiveTarget, b: { session: string; client: string; version: number; anchor: number; head: number }) => request('POST', `${t.base}/live/cursor`, b, t.headers),
  liveSave: (t: LiveTarget, session: string, client: string) => request<LivePull>('POST', `${t.base}/live/save`, { session, client }, t.headers),
  // Sent as the page goes away too, so it must not wait for an answer.
  liveLeave: (t: LiveTarget, session: string, client: string) =>
    fetch(`${t.base}/live/leave`, {
      method: 'POST',
      keepalive: true,
      credentials: 'same-origin',
      headers: { 'X-Browsy': '1', 'Content-Type': 'application/json', ...t.headers },
      body: JSON.stringify({ session, client }),
    }).catch(() => {}),
  textSave: (disk: string, path: string, content: string, etag: string, force = false) =>
    request<{ etag: string; mtime: string }>('PUT', '/api/fs/text', { disk, path, content, etag, force }),
  rename: (disk: string, dir: string, from: string, to: string) => post('/api/fs/rename', { disk, dir, from, to }),
  remove: (disk: string, dir: string, names: string[]) => post<{ trashIds: string[] }>('/api/fs/delete', { disk, dir, names }),
  transfer: (b: { op: 'copy' | 'move'; disk: string; dir: string; names: string[]; destDisk: string; destDir: string; conflict: Conflict }) =>
    post<Job>('/api/fs/transfer', b),

  trash: () => get<TrashItem[]>('/api/trash'),
  trashSettings: () => get<TrashSettings>('/api/trash/settings'),
  setTrashSettings: (s: TrashSettings) => request('PUT', '/api/admin/trash', s),
  restore: (ids: string[]) => post<{ restored: string[] }>('/api/trash/restore', { ids }),
  purge: (ids: string[] | 'all') => post<Job>('/api/trash/purge', ids === 'all' ? { all: true } : { ids }),

  search: (p: SearchParams) => get<SearchResult>(`/api/search?${qs(p)}`),
  indexInfo: () => get<IndexInfo>('/api/index'),
  rescan: (disk: string) => post('/api/admin/index/rescan', { disk }),

  diskHealth: (disk: string, days = 30) => get<DiskHealth>(`/api/disks/${encodeURIComponent(disk)}/health?days=${days}`),
  diskUsage: (disk: string, path: string) => get<Usage>(`/api/disks/${encodeURIComponent(disk)}/usage?${qs({ path })}`),
  checkHealth: () => post('/api/admin/health/check'),
  mounts: () => get<Mounts>('/api/admin/mounts'),
  mountAction: (disk: string, action: MountMode | 'unmount', password: string) =>
    post<{ ok: boolean }>(`/api/admin/mounts/${encodeURIComponent(disk)}`, { action, password }),
  selfTest: (disk: string, kind: 'short' | 'long') => post<{ message: string }>('/api/admin/health/selftest', { disk, kind }),
  alerts: () => get<AlertSettings>('/api/admin/alerts'),
  saveAlerts: (s: Partial<AlertSettings>) => request<AlertSettings>('PUT', '/api/admin/alerts', writableAlerts(s)),
  testAlerts: (s: Partial<AlertSettings>) => post<{ sent: string[] }>('/api/admin/alerts/test', writableAlerts(s)),

  dupes: (p: { disk?: string; sort?: string; offset?: number; limit?: number }) =>
    get<DupeResult>(`/api/dupes?${qs({ disk: p.disk, sort: p.sort, offset: String(p.offset ?? 0), limit: String(p.limit ?? 50) })}`),
  dupesScan: (disks: string[], minSize: number) => post<Job>('/api/dupes/scan', { disks, minSize }),
  dupesTrash: (items: { disk: string; path: string }[]) => post<{ n: number }>('/api/dupes/trash', { items }),
  compareFile: (a: Side, b: Side) => get<CompareFile>(`/api/compare/file?${qs({ adisk: a.disk, apath: a.path, bdisk: b.disk, bpath: b.path })}`),
  compareDir: (a: Side, b: Side) => get<CompareDir>(`/api/compare/dir?${qs({ adisk: a.disk, apath: a.path, bdisk: b.disk, bpath: b.path })}`),
  compareVerify: (a: Side, b: Side) => post<Job>('/api/compare/verify', { a, b }),

  jobs: () => get<Job[]>('/api/jobs'),
  cancelJob: (id: string) => request('DELETE', `/api/jobs/${id}`),

  users: () => get<AdminUser[]>('/api/admin/users'),
  createUser: (u: NewUser) => post<{ id: number; link?: AccountLink; warning?: string }>('/api/admin/users', u),
  twoFactor: () => get<{ mode: 'off' | 'outside' | 'all'; without: { id: number; username: string }[] }>('/api/admin/two-factor'),
  userLink: (id: number, kind: LinkKind, email: boolean) => post<AccountLink>(`/api/admin/users/${id}/link`, { kind, email }),
  revokeUserLink: (id: number) => request('DELETE', `/api/admin/users/${id}/link`),
  setUserAvatar: (id: number, img: Blob) => request('PUT', `/api/admin/users/${id}/avatar`, img, { 'Content-Type': img.type }),
  deleteUserAvatar: (id: number) => request('DELETE', `/api/admin/users/${id}/avatar`),
  updateUser: (id: number, b: { role?: string; disabled?: boolean; password?: string; resetTotp?: boolean; clients?: Clients; only?: string; email?: string; limits?: LimitsUpdate; expiresAt?: number }) =>
    request('PATCH', `/api/admin/users/${id}`, b),
  deleteUser: (id: number) => request('DELETE', `/api/admin/users/${id}`),
  setPermissions: (id: number, perms: Record<string, 'none' | Access>) => request('PUT', `/api/admin/users/${id}/permissions`, perms),
  groups: () => get<Group[]>('/api/admin/groups'),
  createGroup: (name: string, members: number[] = []) => post<{ id: number }>('/api/admin/groups', { name, members }),
  updateGroup: (id: number, b: { name?: string; members?: number[]; limits?: LimitsUpdate }) => request('PATCH', `/api/admin/groups/${id}`, b),
  deleteGroup: (id: number) => request('DELETE', `/api/admin/groups/${id}`),
  grants: (disk: string, path?: string) => get<Grant[]>(`/api/admin/grants?${qs({ disk, path })}`),
  setGrant: (who: { userId?: number; groupId?: number }, disk: string, path: string, access: GrantAccess | 'inherit') =>
    request('PUT', '/api/admin/grants', { ...who, disk, path, access }),
  deleteGrant: (id: number) => request('DELETE', `/api/admin/grants/${id}`),
  spaces: () => get<SpacesInfo>('/api/admin/spaces'),
  createSpace: (name: string) => post<Space>('/api/admin/spaces', { name }),
  renameSpace: (name: string, to: string) => request('PATCH', `/api/admin/spaces/${encodeURIComponent(name)}`, { name: to }),
  deleteSpace: (name: string) => request('DELETE', `/api/admin/spaces/${encodeURIComponent(name)}`),
  forgetDisk: (name: string) => request<{ ok: boolean; deleted: boolean }>('DELETE', `/api/admin/disks/${encodeURIComponent(name)}`),
  copyJobs: () => get<CopyJob[]>('/api/admin/copies'),
  createCopyJob: (j: CopyJobInput) => post<{ id: number }>('/api/admin/copies', j),
  updateCopyJob: (id: number, j: Partial<CopyJobInput>) => request('PATCH', `/api/admin/copies/${id}`, j),
  deleteCopyJob: (id: number) => request('DELETE', `/api/admin/copies/${id}`),
  runCopyJob: (id: number) => post(`/api/admin/copies/${id}/run`),
  folderAccess: (disk: string, path: string) => get<AccessRow[]>(`/api/admin/access?${qs({ disk, path })}`),
  audit: (f: AuditFilter & { before?: number }) =>
    get<AuditPage>(`/api/admin/audit?${qs({ ...f, before: f.before ? String(f.before) : undefined })}`),
  auditCsvUrl: (f: AuditFilter) => `/api/admin/audit.csv?${qs(f)}`,

  office: (url: string) => get<OfficeDoc>(url),

  shares: (p: { all?: boolean; disk?: string; path?: string; module?: string } = {}) =>
    get<Share[]>(`/api/shares?${qs({ all: p.all ? '1' : undefined, disk: p.disk, path: p.path, module: p.module })}`),
  createShare: (b: { module?: string; disk: string; path: string; password?: string; expiresDays?: number; canEdit?: boolean; notify?: boolean }) => post<Share>('/api/shares', b),
  updateShare: (id: number, b: { revoked?: boolean; expiresDays?: number; canEdit?: boolean; notify?: boolean }) => request('PATCH', `/api/shares/${id}`, b),
  deleteShare: (id: number) => request('DELETE', `/api/shares/${id}`),
  publicShare: (token: string) => get<PublicShare>(`/api/s/${encodeURIComponent(token)}`),
  unlockShare: (token: string, password: string) => post(`/api/s/${encodeURIComponent(token)}/unlock`, { password }),
  shareList: (token: string, path: string) =>
    get<{ path: string; entries: Entry[] }>(`/api/s/${encodeURIComponent(token)}/list?${qs({ path })}`),

  clientLogin: (token: string) =>
    get<{ client: string; ip: string; outside: boolean; created: string; server: string; sameAddress: boolean; yourIp: string }>(
      `/api/client-login/${encodeURIComponent(token)}`,
    ),
  clientLoginGrant: (token: string, name: string) =>
    post<{ ok: boolean; appLink?: string }>(`/api/client-login/${encodeURIComponent(token)}`, { name }),
  clientLoginDeny: (token: string) => request('DELETE', `/api/client-login/${encodeURIComponent(token)}`),
  appPasswords: () => get<AppPassword[]>('/api/me/app-passwords'),
  createAppPassword: (name: string) => post<{ id: number; name: string; password: string }>('/api/me/app-passwords', { name }),
  deleteAppPassword: (id: number) => request('DELETE', `/api/me/app-passwords/${id}`),
  agents: () => get<Agents>('/api/me/agents'),
  createAgent: (name: string, may: AgentMay) => post<{ id: number; name: string; key: string }>('/api/me/agents', { name, ...may }),
  changeAgent: (id: number, may: AgentMay) => request('PUT', `/api/me/agents/${id}`, may),
  deleteAgent: (id: number) => request('DELETE', `/api/me/agents/${id}`),
  letAgentsIn: (on: boolean) => request('PUT', '/api/admin/agents', { on }),
  suggestions: () => get<Suggestion[]>('/api/suggestions'),
  suggestion: (id: number) => get<SuggestedItem[]>(`/api/suggestions/${id}`),
  answerSuggestions: (items: number[], answer: 'yes' | 'no' | 'undo' | 'wait') => post<{ n: number }>('/api/suggestions/answer', { items, answer }),
  passkeys: () => get<Passkey[]>('/api/me/passkeys'),
  passkeyRegisterBegin: () => post<{ id: string; options: { publicKey: unknown } }>('/api/me/passkeys/begin'),
  passkeyRegisterFinish: (id: string, name: string, credential: unknown) => post('/api/me/passkeys/finish', { id, name, credential }),
  renamePasskey: (id: string, name: string) => request('PATCH', `/api/me/passkeys/${id}`, { name }),
  deletePasskey: (id: string) => request('DELETE', `/api/me/passkeys/${id}`),
  passkeyLoginBegin: () => post<{ id: string; options: { publicKey: unknown } }>('/api/auth/passkey/begin'),
  passkeyLoginFinish: (id: string, credential: unknown) => post('/api/auth/passkey/finish', { id, credential }),

  similar: (p: { disk?: string; threshold: number; offset?: number; limit?: number }) =>
    get<SimilarResult>(`/api/similar?${qs({ disk: p.disk, threshold: String(p.threshold), offset: String(p.offset ?? 0), limit: String(p.limit ?? 30) })}`),
  similarScan: (disks: string[]) => post<Job>('/api/similar/scan', { disks }),
  similarTrash: (items: { disk: string; path: string }[]) => post<{ n: number }>('/api/similar/trash', { items }),

  // Documents: Markdown notes with [[wiki links]], and files made by the PDF tools.
  notes: (disk: string, path: string) => get<NotesList>(`/api/notes?${qs({ disk, path })}`),
  backlinks: (disk: string, path: string) => get<Backlinks>(`/api/notes/backlinks?${qs({ disk, path })}`),
  saveNew: (disk: string, dir: string, name: string, data: Blob) =>
    request<{ name: string; path: string }>('POST', `/api/fs/save-new?${qs({ disk, dir, name })}`, data, { 'Content-Type': data.type || 'application/octet-stream' }),

  // Home-server care: backup checks and storage by type
  checkCopyJob: (id: number) => post<Job>(`/api/admin/copies/${id}/check`),
  diskCategories: (disk: string) => get<DiskCategories>(`/api/disks/${encodeURIComponent(disk)}/categories`),
  autoCheck: (kind: AutoCheckKind) => get<AutoCheck | null>(`/api/autocheck/${kind}`),
  setAutoCheck: (kind: AutoCheckKind, enabled: boolean) => request<AutoCheck>('PUT', `/api/autocheck/${kind}`, { enabled }),
}

// A notes root (disk-relative) and the notes in it, with paths relative to it.
export type NoteItem = { path: string; name: string; size: number; mtime: string }
export type NotesList = { root: string; marker: boolean; note: string; notes: NoteItem[]; truncated: boolean }
export type Backlinks = { root: string; note: string; backlinks: { path: string; name: string; lines: { line: number; text: string }[] }[]; truncated: boolean }

// ---- Home-server care: SMART trends, backup checks, storage by type ----

// How a SMART counter changed over the chosen period.
export type HealthTrend = { counter: 'reallocated' | 'pending' | 'uncorrectable' | 'crc'; first: number; last: number; change: number; perMonth: number; days: number }

export type CopyCheckReport = {
  sourceFiles: number
  present: number
  newSince: number
  missing: number
  missingList?: string[]
  different: number
  differentList?: string[]
  extra: number
  extraList?: string[]
  sampled: number
  sampleBytes: number
  sampleList?: string[]
  errors?: string[]
  errorCount: number
  note?: string
}
export type CopyCheck = { id: number; startedAt: string; finishedAt?: string; status: 'running' | 'ok' | 'problems' | 'unavailable' | 'failed'; scheduled: boolean; report?: CopyCheckReport }

export type StorageCategory = 'videos' | 'photos' | 'music' | 'documents' | 'archives' | 'backups' | 'other'
export type DiskCategories = { disk: string; size: number; files: number; categories: { name: StorageCategory; size: number; files: number }[]; indexed: boolean }

// The server reports which secrets are set and which channels are active;
// those fields are read-only.
function writableAlerts(s: Partial<AlertSettings>) {
  const { ntfyTokenSet: _a, telegramTokenSet: _b, smtpPassSet: _c, channels: _d, ...rest } = s
  return rest
}

// ---- Files and sharing: upload requests, link emails, saved searches, tags ----

// A link that lets people without an account put files into a folder.
export type UploadRequest = {
  id: number
  token: string
  disk: string
  path: string
  name: string
  label?: string // shown to uploaders instead of the folder's name
  hasPassword: boolean
  expiresAt?: string
  expired: boolean
  revoked: boolean
  maxBytes: number // all files together; 0 = any
  maxFile: number // one file; 0 = any
  nameMode: 'folder' | 'prefix' // the uploader's name: a folder of theirs, or in front of the file's
  createdAt: string
  files: number
  bytes: number
  lastUploadAt?: string
  notify: boolean
  open: number // unfinished uploads
  owner?: string
  url?: string
}
// An upload through a link that hasn't finished yet, as its owner sees it.
export type OpenUpload = { id: string; name: string; size: number; received: number; activeAt: string }
export type UploadRequestSettings = { label?: string; maxBytes?: number; maxFile?: number; nameMode?: 'folder' | 'prefix'; notify?: boolean }
// What an uploader sees: behind a password, only needsPassword and unlocked.
export type PublicUploadRequest = {
  needsPassword: boolean
  unlocked: boolean
  title?: string
  owner?: string
  expiresAt?: string
  maxBytes?: number
  maxFile?: number
  left?: number // bytes the link still takes, when it has a total limit
  nameMode?: 'folder' | 'prefix'
}
export type SavedSearch = { id: number; name: string; params: Record<string, string>; createdAt: string }
export type LabelColor = 'red' | 'orange' | 'yellow' | 'green' | 'blue' | 'purple' | 'gray'
export type ItemTags = { tags: string[]; label: LabelColor | '' }

export const sharingApi = {
  uploadRequests: (p: { all?: boolean; disk?: string; path?: string } = {}) =>
    get<UploadRequest[]>(`/api/upload-requests?${qs({ all: p.all ? '1' : undefined, disk: p.disk, path: p.disk !== undefined ? (p.path ?? '') : undefined })}`),
  createUploadRequest: (b: UploadRequestSettings & { disk: string; path: string; password?: string; expiresDays?: number }) => post<UploadRequest>('/api/upload-requests', b),
  updateUploadRequest: (id: number, b: UploadRequestSettings & { revoked?: boolean; expiresDays?: number }) => request('PATCH', `/api/upload-requests/${id}`, b),
  deleteUploadRequest: (id: number) => request('DELETE', `/api/upload-requests/${id}`),
  requestUploads: (id: number) => get<OpenUpload[]>(`/api/upload-requests/${id}/uploads`),
  // upload: one upload's id, or 'all'
  cancelRequestUpload: (id: number, upload: string) => request('DELETE', `/api/upload-requests/${id}/uploads/${encodeURIComponent(upload)}`),
  linkEmail: () => get<{ canEmail: boolean; reason: string }>('/api/link-email'),

  publicUpload: (token: string) => get<PublicUploadRequest>(`/api/u/${encodeURIComponent(token)}`),
  unlockUpload: (token: string, password: string) => post(`/api/u/${encodeURIComponent(token)}/unlock`, { password }),
  startPublicUpload: (token: string, b: { name: string; size: number; from: string }) =>
    post<{ id?: string; offset?: number; done?: boolean }>(`/api/u/${encodeURIComponent(token)}/files`, b),
  publicUploadStatus: (token: string, id: string) => get<{ id: string; offset: number }>(`/api/u/${encodeURIComponent(token)}/files/${id}`),
  cancelPublicUpload: (token: string, id: string) => request('DELETE', `/api/u/${encodeURIComponent(token)}/files/${id}`),
  publicChunkUrl: (token: string, id: string) => `/api/u/${encodeURIComponent(token)}/files/${id}`,

  savedSearches: () => get<SavedSearch[]>('/api/saved-searches'),
  saveSearch: (name: string, params: Record<string, string>) => post<SavedSearch>('/api/saved-searches', { name, params }),
  updateSavedSearch: (id: number, b: { name?: string; params?: Record<string, string> }) => request('PATCH', `/api/saved-searches/${id}`, b),
  deleteSavedSearch: (id: number) => request('DELETE', `/api/saved-searches/${id}`),

  tags: () => get<{ tag: string; count: number }[]>('/api/tags'),
  folderTags: (disk: string, path: string) => get<Record<string, ItemTags>>(`/api/tags/folder?${qs({ disk, path })}`),
  itemTags: (disk: string, path: string) => get<ItemTags>(`/api/tags/item?${qs({ disk, path })}`),
  setItemTags: (b: { disk: string; path: string; tags?: string[]; label?: LabelColor | '' }) => request<ItemTags>('PUT', '/api/tags/item', b),
  batchTags: (b: { disk: string; dir: string; names: string[]; add?: string[]; remove?: string[]; label?: LabelColor | '' }) =>
    post<{ changed: number }>('/api/tags/batch', b),
}

// ---- Media: photo timeline and map, video frames, chapters (internal/api/media.go) ----

export type TimelinePhoto = {
  name: string // relative to the folder asked for
  taken: string // "2024-05-01T12:30:05", local time
  exact: boolean // from the photo itself, not the file's time
  lat?: number
  lon?: number
  size: number
  mtime: string
}
export type TimelineEvent = { from: string; to: string; start: number; count: number; days: { date: string; start: number; count: number }[] }
export type Timeline = { photos: TimelinePhoto[]; events: TimelineEvent[]; more: boolean; pending: number }
export type Chapter = { start: number; end?: number; title: string }
export type ChapterInfo = { duration?: number; chapters: Chapter[] }

export const photoTimeline = (disk: string, path: string) =>
  get<Timeline>(`/api/fs/photos?${qs({ disk, path, tz: String(-new Date().getTimezoneOffset()) })}`)
export const framesUrl = (disk: string, path: string) => `/api/fs/frames?${qs({ disk, path })}`
export const FRAME_COUNT = 10

// ---- Calendars (internal/api/calendar_api.go) ----

export type CalAccess = 'owner' | 'write' | 'read'
export type CalShare = { id: number; userId?: number; groupId?: number; name: string; access: 'read' | 'write' }
export type Calendar = {
  id: number
  ownerId: number
  owner: string
  slug: string
  name: string
  color: string
  description: string
  order: number
  components: string[]
  access: CalAccess
  events: number
  shares?: CalShare[] // the owner's own calendars only
  link?: string // the subscription address, when there is one
  caldav: string // this calendar's address for apps
}
export type CalendarList = { calendars: Calendar[]; caldav: string; username: string; apps: boolean }
export type CalObject = { calendar: number; name: string; uid: string; component: string; etag: string; data: string; modified: string }
export type EventInput = {
  name?: string // the event changed; none for a new one
  etag?: string
  summary: string
  location: string
  description: string
  allDay: boolean
  start: string // 2026-12-14T10:00, or 2026-12-14 all day
  end: string // all day: the last day
  tz: string
  repeat: '' | 'DAILY' | 'WEEKLY' | 'MONTHLY' | 'YEARLY' | 'KEEP'
  interval: number
  until: string // 2027-06-30 or ""
  only?: string // just this one of a repeating event: its start by the repeat
  reminders?: number[] // minutes before the start; left out, they stay as they are
}

export const calendarsApi = {
  list: () => get<CalendarList>('/api/calendars'),
  create: (name: string, color: string, tasks?: boolean) => post<Calendar>('/api/calendars', { name, color, tasks }),
  update: (id: number, b: { name?: string; color?: string; description?: string }) => request<Calendar>('PATCH', `/api/calendars/${id}`, b),
  remove: (id: number) => request('DELETE', `/api/calendars/${id}`),
  events: (from: Date, to: Date, ids?: number[]) =>
    get<CalObject[]>(`/api/calendars/events?${qs({ from: from.toISOString(), to: to.toISOString(), ids: ids?.join(',') })}`),
  saveEvent: (cal: number, e: EventInput) => request<{ name: string; etag: string }>('PUT', `/api/calendars/${cal}/events`, e),
  // only: just that one of a repeating event
  deleteEvent: (cal: number, name: string, etag: string, only?: string, tz?: string) => request('DELETE', `/api/calendars/${cal}/events?${qs({ name, etag, only, tz })}`),
  share: (cal: number, b: { userId?: number; groupId?: number; access: 'read' | 'write' }) => request<CalShare[]>('PUT', `/api/calendars/${cal}/shares`, b),
  unshare: (cal: number, share: number) => request<CalShare[]>('DELETE', `/api/calendars/${cal}/shares/${share}`),
  makeLink: (cal: number) => post<{ link: string }>(`/api/calendars/${cal}/link`),
  removeLink: (cal: number) => request('DELETE', `/api/calendars/${cal}/link`),
}

// ---- Tasks (internal/api/tasks.go): the lists are calendars ----

export type Task = {
  list: number
  name: string
  etag: string
  uid: string
  parent?: string // the uid of the task it is a part of
  title: string
  notes?: string
  due?: string // 2027-01-31, or 2027-01-31T10:00
  priority?: 'high' | 'medium' | 'low'
  done: boolean
  doneAt?: number
  repeat?: 'daily' | 'weekly' | 'monthly' | 'yearly' | 'keep'
  interval?: number
  reminders?: number[] // minutes before it is due
  made: number
}
export type TaskLists = { lists: Calendar[]; tasks: Task[]; caldav: string; username: string; apps: boolean }
export type TaskInput = Partial<Pick<Task, 'name' | 'etag' | 'list' | 'notes' | 'due' | 'priority' | 'repeat' | 'interval' | 'reminders'>> & { title: string }

const TZ = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

export const tasksApi = {
  list: () => get<TaskLists>(`/api/tasks?${qs({ tz: TZ })}`),
  add: (list: number, tasks: TaskInput[]) => post(`/api/tasks/${list}`, { tasks: tasks.map((t) => ({ ...t, tz: TZ })) }),
  save: (list: number, t: TaskInput) => request('PUT', `/api/tasks/${list}`, { ...t, tz: TZ }),
  remove: (t: Task) => request('DELETE', `/api/tasks/${t.list}?${qs({ name: t.name, etag: t.etag })}`),
  tick: (t: Task, done: boolean) => post(`/api/tasks/${t.list}/done`, { name: t.name, done, tz: TZ }),
  clear: (list: number) => request('DELETE', `/api/tasks/${list}/done`),
}

// ---- Contacts (internal/api/contacts.go) ----

export type CardValue = { n?: number; type: string; value: string } // n: which of the contact's it is
export type CardAddress = { n?: number; type: string; street: string; city: string; region: string; code: string; country: string }
export type ContactInfo = {
  name: string
  prefix?: string
  first?: string
  middle?: string
  last?: string
  suffix?: string
  nick?: string
  org?: string
  dept?: string
  title?: string
  phones?: CardValue[]
  emails?: CardValue[]
  links?: CardValue[]
  addresses?: CardAddress[]
  birthday?: string // 1985-04-12, or --04-12
  note?: string
  photo?: boolean
}
export type SavedContact = { id: number; book: number; etag: string; modified: number; info: ContactInfo; groups?: string[]; file: string }
export type AddressBook = Omit<Calendar, 'caldav' | 'link' | 'components' | 'events'> & { carddav: string; events?: number } // events: how many contacts, counted on the page
export type ContactList = { books: AddressBook[]; contacts: SavedContact[]; groups: string[]; carddav: string; username: string; apps: boolean }

const books = '/api/contacts/books'
export const contactsApi = {
  list: () => get<ContactList>('/api/contacts'),
  save: (id: number | undefined, c: ContactInfo & { book?: number; etag?: string; groups: string[] }) => request<{ id: number }>(id ? 'PUT' : 'POST', id ? `/api/contacts/${id}` : '/api/contacts', c),
  remove: (c: SavedContact) => request('DELETE', `/api/contacts/${c.id}?${qs({ etag: c.etag })}`),
  photoUrl: (c: SavedContact) => `/api/contacts/${c.id}/photo?${qs({ v: c.etag })}`,
  vcfUrl: (c: SavedContact) => `/api/contacts/${c.id}/vcf`,
  setPhoto: (id: number, img?: Blob) => request(img ? 'PUT' : 'DELETE', `/api/contacts/${id}/photo`, img),
  group: (ids: number[], group: string, isIn: boolean) => post('/api/contacts/groups', { ids, group, in: isIn }),
  duplicates: () => get<number[][]>('/api/contacts/duplicates'),
  apart: (ids: number[]) => post('/api/contacts/apart', { ids }),
  merge: (ids: number[]) => post<{ id: number }>('/api/contacts/merge', { ids }),
  newBook: (name: string) => post<AddressBook>(books, { name }),
  renameBook: (id: number, name: string) => request('PATCH', `${books}/${id}`, { name }),
  removeBook: (id: number) => request('DELETE', `${books}/${id}`),
  share: (id: number, b: { userId?: number; groupId?: number; access: 'read' | 'write' }) => request('PUT', `${books}/${id}/shares`, b),
  unshare: (id: number, share: number) => request('DELETE', `${books}/${id}/shares/${share}`),
  exportUrl: (id: number) => `${books}/${id}/export`,
  import: (id: number, file: Blob) => post<{ added: number; there: number; bad: number }>(`${books}/${id}/import`, file),
}
