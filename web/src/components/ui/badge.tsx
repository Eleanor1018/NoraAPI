import type { ComponentProps } from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium leading-5 transition-colors whitespace-nowrap',
  {
    variants: {
      variant: {
        default: 'bg-primary-container text-on-primary-container',
        tonal: 'bg-surface-container text-on-surface-variant',
        secondary: 'bg-secondary-container text-on-secondary-container',
        success: 'bg-success-container text-on-success-container',
        info: 'bg-info-container text-on-info-container',
        warning: 'bg-warning-container text-on-warning-container',
        error: 'bg-error-container text-on-error-container',
        outline: 'border border-outline-variant bg-surface-container-lowest text-on-surface-variant',
      },
    },
    defaultVariants: {
      variant: 'tonal',
    },
  },
)

export type BadgeProps = ComponentProps<'span'> & VariantProps<typeof badgeVariants>

function Badge({ className, variant, ...props }: BadgeProps) {
  return (
    <span
      data-slot="badge"
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    />
  )
}

export { Badge, badgeVariants }
