import { cn } from '@/lib/utils'

const sizes = { sm: 'size-8', md: 'size-10', lg: 'size-12' }

export function BrandMark({ size = 'md', className }: {
  size?: keyof typeof sizes
  className?: string
}) {
  return (
    <img
      src={`${import.meta.env.BASE_URL}favicon.svg`}
      alt=""
      className={cn('shrink-0', sizes[size], className)}
    />
  )
}
