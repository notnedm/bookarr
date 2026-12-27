import { Badge, type BadgeColor } from '../ui/Badge'

const EVENTS: Record<string, [string, BadgeColor]> = {
  grabbed: ['Grabbed', 'indigo'],
  imported: ['Imported', 'green'],
  converted: ['Converted', 'sky'],
  renamed: ['Renamed', 'sky'],
  uploaded: ['Uploaded', 'green'],
  blocklisted: ['Blocklisted', 'red'],
  downloadFailed: ['Download failed', 'red'],
  importFailed: ['Import failed', 'red'],
  fileDeleted: ['File deleted', 'yellow'],
  bookAdded: ['Added', 'sky'],
  bookDeleted: ['Removed', 'yellow'],
  requested: ['Requested', 'purple'],
  approved: ['Approved', 'green'],
  declined: ['Declined', 'red'],
}

export const HISTORY_EVENTS = Object.entries(EVENTS).map(([value, [label]]) => ({ value, label }))

export function EventBadge({ event }: { event: string }) {
  const [label, color] = EVENTS[event] ?? [event, 'gray']
  return <Badge color={color}>{label}</Badge>
}
