import type { ReactNode } from 'react'
import type { DownloadStatus, MediaStatus, MediaType, Protocol, RequestStatus } from '../../api/types'

export type BadgeColor = 'gray' | 'green' | 'indigo' | 'yellow' | 'red' | 'sky' | 'purple' | 'amber' | 'teal'

const COLORS: Record<BadgeColor, string> = {
  gray: 'bg-gray-600 text-gray-100',
  green: 'bg-green-500/80 text-white',
  indigo: 'bg-indigo-500/80 text-white',
  yellow: 'bg-yellow-500/80 text-yellow-950',
  red: 'bg-red-600/80 text-white',
  sky: 'bg-sky-600/80 text-white',
  purple: 'bg-purple-600/80 text-white',
  amber: 'bg-[#e5a00d] text-gray-900',
  teal: 'bg-teal-600/80 text-white',
}

export function Badge({ color = 'gray', className = '', children }: { color?: BadgeColor; className?: string; children: ReactNode }) {
  return (
    <span className={`inline-flex items-center gap-1 whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-medium ${COLORS[color]} ${className}`}>
      {children}
    </span>
  )
}

const STATUSES: Record<MediaStatus | RequestStatus | DownloadStatus, [string, BadgeColor]> = {
  unknown: ['Not requested', 'gray'],
  pending: ['Pending', 'yellow'],
  processing: ['Processing', 'indigo'],
  approved: ['Approved', 'indigo'],
  available: ['Available', 'green'],
  declined: ['Declined', 'red'],
  failed: ['Failed', 'red'],
  queued: ['Queued', 'gray'],
  downloading: ['Downloading', 'indigo'],
  paused: ['Paused', 'yellow'],
  completed: ['Completed', 'indigo'],
  importing: ['Importing', 'indigo'],
  imported: ['Imported', 'green'],
  importBlocked: ['Import blocked', 'red'],
}

export function StatusBadge({ status, className }: { status: MediaStatus | RequestStatus | DownloadStatus; className?: string }) {
  const [label, color] = STATUSES[status]
  return (
    <Badge color={color} className={className}>
      {label}
    </Badge>
  )
}

const PROTOCOLS: Record<Protocol, [string, BadgeColor]> = {
  torrent: ['Torrent', 'gray'],
  usenet: ['Usenet', 'indigo'],
  irc: ['IRC', 'teal'],
}

export function ProtocolPill({ protocol }: { protocol: Protocol }) {
  const [label, color] = PROTOCOLS[protocol]
  return <Badge color={color}>{label}</Badge>
}

export function MediaPill({ type, className = '' }: { type: MediaType; className?: string }) {
  return (
    <Badge color={type === 'ebook' ? 'sky' : 'purple'} className={`text-[10px] font-bold tracking-wide ${className}`}>
      {type === 'ebook' ? 'EBOOK' : 'AUDIO'}
    </Badge>
  )
}
