import type { AuthMethod } from '../../api/types'
import { Badge, type BadgeColor } from '../ui/Badge'

const PROVIDERS: Record<AuthMethod, [string, BadgeColor]> = {
  plex: ['Plex', 'amber'],
  local: ['Local', 'gray'],
  oidc: ['SSO', 'indigo'],
}

export function ProviderBadge({ provider }: { provider: AuthMethod }) {
  const [label, color] = PROVIDERS[provider]
  return <Badge color={color}>{label}</Badge>
}
