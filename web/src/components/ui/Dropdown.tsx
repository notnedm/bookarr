import { Menu, MenuButton, MenuItem, MenuItems } from '@headlessui/react'
import type { ComponentType, ReactNode, SVGProps } from 'react'
import { Link } from 'react-router'

export interface DropdownItem {
  label: string
  icon?: ComponentType<SVGProps<SVGSVGElement>>
  /** Navigate when set; otherwise onClick runs. */
  to?: string
  onClick?: () => void
  danger?: boolean
}

interface DropdownProps {
  /** Content of the trigger button. */
  trigger: ReactNode
  triggerLabel?: string
  triggerClassName?: string
  header?: ReactNode
  items: DropdownItem[]
}

export function Dropdown({ trigger, triggerLabel, triggerClassName, header, items }: DropdownProps) {
  return (
    <Menu>
      <MenuButton aria-label={triggerLabel} className={triggerClassName}>
        {trigger}
      </MenuButton>
      <MenuItems
        transition
        anchor="bottom end"
        className="z-50 w-56 rounded-md bg-gray-700 py-1 shadow-2xl ring-1 ring-gray-600 transition [--anchor-gap:0.5rem] focus:outline-none data-closed:scale-95 data-closed:opacity-0"
      >
        {header}
        {items.map(({ label, icon: Icon, to, onClick, danger }) => {
          const className = `flex w-full items-center gap-2 px-4 py-2 text-left text-sm data-focus:bg-gray-600 ${danger ? 'text-red-300' : 'text-gray-200'}`
          const content = (
            <>
              {Icon && <Icon className="size-4" />}
              {label}
            </>
          )
          return (
            <MenuItem key={label}>
              {to ? (
                <Link to={to} className={className}>
                  {content}
                </Link>
              ) : (
                <button type="button" onClick={onClick} className={className}>
                  {content}
                </button>
              )}
            </MenuItem>
          )
        })}
      </MenuItems>
    </Menu>
  )
}
