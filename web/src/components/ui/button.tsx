import type { ComponentProps } from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const buttonVariants = cva(
  'inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-full text-sm font-medium transition-all duration-150 ease-out select-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/35 focus-visible:ring-offset-2 focus-visible:ring-offset-surface disabled:pointer-events-none disabled:opacity-45 active:scale-[0.985] cursor-pointer [&_svg]:pointer-events-none [&_svg]:shrink-0',
  {
    variants: {
      variant: {
        default:
          'bg-primary text-primary-foreground shadow-[0_1px_2px_rgba(21,28,36,0.14)] hover:bg-primary/92 hover:shadow-[0_2px_6px_rgba(23,87,120,0.22)]',
        tonal:
          'bg-secondary-container text-on-secondary-container hover:bg-secondary-container/78',
        primaryTonal:
          'bg-primary-container text-on-primary-container hover:bg-primary-container/80',
        warningTonal:
          'bg-warning-container text-on-warning-container hover:brightness-[0.96]',
        successTonal:
          'bg-success-container text-on-success-container hover:brightness-[0.96]',
        destructive:
          'bg-destructive text-destructive-foreground shadow-[0_1px_2px_rgba(186,43,37,0.18)] hover:bg-destructive/92',
        outline:
          'border border-outline-variant bg-surface-container-lowest text-on-surface hover:bg-surface-container-low hover:border-outline/50',
        ghost:
          'text-on-surface-variant hover:bg-surface-container hover:text-on-surface',
      },
      size: {
        default: 'h-10 px-4.5',
        sm: 'h-8.5 px-3.5 text-xs',
        lg: 'h-11 px-6 text-sm',
        icon: 'h-9.5 w-9.5',
        iconSm: 'h-8 w-8',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
)

export type ButtonProps = ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean
  }

function Button({
  className,
  variant,
  size,
  asChild = false,
  type = 'button',
  ...props
}: ButtonProps) {
  const Comp = asChild ? Slot : 'button'

  return (
    <Comp
      data-slot="button"
      type={asChild ? undefined : type}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
