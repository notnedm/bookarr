import { api } from './client'
import type { EnvManaged } from './types'

export const NOTIFICATION_EVENTS = [
  ['request.pending', 'Request awaiting approval'],
  ['request.approved', 'Request approved'],
  ['request.declined', 'Request declined'],
  ['media.available', 'Requested book available'],
  ['watchlist.available', 'Watchlist book available'],
  ['download.failed', 'Download failed'],
  ['import.blocked', 'Import needs attention'],
  ['conversion.completed', 'Kindle copy ready'],
  ['conversion.failed', 'Kindle conversion failed'],
] as const

export type NotificationAgent = 'email' | 'webhook' | 'ntfy'

export interface NotificationSettings extends EnvManaged {
  emailEnabled: boolean
  emailEvents: string[]
  smtpHost: string
  smtpPort: number
  smtpSecurity: 'starttls' | 'tls' | 'none'
  smtpUsername: string
  smtpPassword: string
  emailFrom: string
  emailFromName: string
  emailToManagers: boolean
  emailToUsers: boolean
  emailExtraRecipients: string[]
  webhookEnabled: boolean
  webhookUrl: string
  webhookEvents: string[]
  webhookAuthHeader: string
  webhookTemplate: string
  ntfyEnabled: boolean
  ntfyUrl: string
  ntfyTopic: string
  ntfyToken: string
  ntfyEvents: string[]
  ntfyPriority: number
}

/** Sends a test notification with the given, possibly unsaved, settings. */
export const testNotification = (agent: NotificationAgent, settings: NotificationSettings) =>
  api.post('settings/notifications/test', { agent, settings: { ...settings, envManaged: undefined } })
