import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

function Input({ className, type = 'text', ...props }: ComponentProps<'input'>) {
  return (
    <input
      data-slot="input"
      type={type}
      className={cn(
        'flex h-11 w-full rounded-[14px] border border-outline-variant bg-surface-container-lowest px-3.5 py-2 text-sm text-on-surface transition-all duration-150 placeholder:text-on-surface-variant/65 focus-visible:border-primary focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-primary/18 disabled:cursor-not-allowed disabled:opacity-50',
        className,
      )}
      {...props}
    />
  )
}

export { Input }
