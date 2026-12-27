import type { ShelfStatus } from '../../api/types'

export const SHELF_STATUSES: ShelfStatus[] = ['want', 'reading', 'finished']

export const SHELF_LABELS: Record<ShelfStatus, string> = { want: 'Want to read', reading: 'Reading', finished: 'Finished' }

/** Background of the bookmark per status. */
export const SHELF_COLORS: Record<ShelfStatus, string> = { want: 'bg-indigo-500', reading: 'bg-amber-500', finished: 'bg-green-500' }

/** Whether a shelf book comes from an import no provider could match: it has no book page. */
export const isImported = (foreignId: string) => foreignId.startsWith('import:')

/** Whether Unbound is promoted: 1 December to 15 January. */
export function inUnboundSeason(now = new Date()): boolean {
  return now.getMonth() === 11 || (now.getMonth() === 0 && now.getDate() <= 15)
}

/** The year an Unbound is about: until 15 January it is still the one just ending. */
export function unboundYear(now = new Date()): number {
  return now.getMonth() === 0 && now.getDate() <= 15 ? now.getFullYear() - 1 : now.getFullYear()
}

/** Local calendar date of a timestamp as yyyy-mm-dd, the value of a date input. */
export function dateInputValue(iso: string | Date): string {
  const date = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** Timestamp for a picked date: local noon, but never in the future. */
export function dateToTimestamp(value: string): string {
  return new Date(Math.min(new Date(`${value}T12:00:00`).getTime(), Date.now())).toISOString()
}
