import type { ComponentProps } from 'react'
import { Spinner } from './feedback'

export type ButtonVariant = 'primary' | 'secondary' | 'danger' | 'success' | 'ghost'
export type ButtonSize = 'sm' | 'md' | 'lg'

const VARIANTS: Record<ButtonVariant, string> = {
  primary: 'border-indigo-500 bg-indigo-600/90 text-white hover:bg-indigo-500',
  secondary: 'border-gray-600 bg-gray-700/80 text-gray-100 hover:bg-gray-600',
  danger: 'border-red-500 bg-red-600/90 text-white hover:bg-red-500',
  success: 'border-green-500 bg-green-600/90 text-white hover:bg-green-500',
  ghost: 'border-transparent text-gray-300 hover:bg-gray-700/70 hover:text-white',
}

const SIZES: Record<ButtonSize, string> = {
  sm: 'gap-1.5 px-2.5 py-1 text-xs',
  md: 'gap-2 px-4 py-2 text-sm',
  lg: 'gap-2 px-6 py-3 text-base',
}

/** Button styling for links and anchors that look like buttons. */
export function buttonClasses(variant: ButtonVariant = 'primary', size: ButtonSize = 'md', className = ''): string {
  return `inline-flex items-center justify-center rounded-md border font-medium transition focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-400 disabled:opacity-50 [&>svg]:size-4 [&>svg]:shrink-0 ${VARIANTS[variant]} ${SIZES[size]} ${className}`
}

interface ButtonProps extends ComponentProps<'button'> {
  variant?: ButtonVariant
  size?: ButtonSize
  loading?: boolean
}

export function Button({ variant, size, loading, disabled, className, children, type = 'button', ...props }: ButtonProps) {
  return (
    <button type={type} disabled={disabled || loading} className={buttonClasses(variant, size, className)} {...props}>
      {loading && <Spinner className="size-4" />}
      {children}
    </button>
  )
}
