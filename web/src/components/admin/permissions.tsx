import { Permission } from '../../api/types'
import { Checkbox } from '../ui/form'

const PERMISSIONS: [number, string, string][] = [
  [Permission.Admin, 'Admin', 'Full access to everything'],
  [Permission.ManageSettings, 'Manage settings', 'Change all application settings'],
  [Permission.ManageUsers, 'Manage users', 'Edit and remove users'],
  [Permission.ManageRequests, 'Manage requests', 'Approve and decline requests'],
  [Permission.ManageLibrary, 'Manage library', 'Add, search, import and delete books'],
  [Permission.Request, 'Request', 'Request books'],
  [Permission.AutoApprove, 'Auto-approve', 'Own requests are approved automatically'],
  [Permission.Download, 'Download', 'Download files from the library'],
]

export function permissionSummary(permissions: number): string {
  if (permissions & Permission.Admin) return 'Admin'
  return PERMISSIONS.filter(([bit]) => permissions & bit).map(([, label]) => label).join(', ') || 'None'
}

export function PermissionFields({ value, onChange }: { value: number; onChange: (value: number) => void }) {
  const admin = (value & Permission.Admin) !== 0
  return (
    <div className="space-y-2">
      {PERMISSIONS.map(([bit, label, description]) => {
        const implied = admin && bit !== Permission.Admin
        return (
          <Checkbox
            key={bit}
            label={label}
            description={description}
            disabled={implied}
            checked={implied || (value & bit) !== 0}
            onChange={(e) => onChange(e.target.checked ? value | bit : value & ~bit)}
          />
        )
      })}
    </div>
  )
}
