import type { ComponentProps } from 'react'

export function Table({ className = '', ...props }: ComponentProps<'table'>) {
  return (
    <div className="overflow-x-auto rounded-xl ring-1 ring-gray-700">
      <table className={`min-w-full divide-y divide-gray-700 text-left text-sm ${className}`} {...props} />
    </div>
  )
}

export function THead(props: ComponentProps<'thead'>) {
  return <thead className="bg-gray-800 text-xs tracking-wide text-gray-400 uppercase" {...props} />
}

export function TBody(props: ComponentProps<'tbody'>) {
  return <tbody className="divide-y divide-gray-700 bg-gray-800/40" {...props} />
}

export function Tr({ className = '', ...props }: ComponentProps<'tr'>) {
  return <tr className={`[tbody>&]:hover:bg-gray-800 ${className}`} {...props} />
}

export function Th({ className = '', ...props }: ComponentProps<'th'>) {
  return <th className={`px-4 py-3 font-semibold whitespace-nowrap ${className}`} {...props} />
}

export function Td({ className = '', ...props }: ComponentProps<'td'>) {
  return <td className={`px-4 py-3 align-middle text-gray-300 ${className}`} {...props} />
}
