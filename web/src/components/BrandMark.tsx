import { cn } from '@/lib/utils'

interface BrandMarkProps {
  size?: 'sm' | 'md' | 'lg'
  className?: string
}

const sizeClasses: Record<NonNullable<BrandMarkProps['size']>, string> = {
  sm: 'h-8 w-8',
  md: 'h-9.5 w-9.5',
  lg: 'h-12 w-12',
}

export function BrandMark({ size = 'md', className }: BrandMarkProps) {
  return (
    <svg
      viewBox="0 0 44 44"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
      className={cn(sizeClasses[size], 'shrink-0', className)}
    >
      <rect width="44" height="44" rx="13" fill="#175778" />
      <rect
        x="4"
        y="4"
        width="36"
        height="36"
        rx="10"
        fill="#246E94"
        fillOpacity="0.45"
      />
      <path
        d="M14 30V14L30 30V14"
        stroke="#F6FAFD"
        strokeWidth="3.3"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="14" cy="14" r="3" fill="#9EE2C4" />
      <circle cx="30" cy="30" r="3" fill="#A9DBFA" />
      <circle cx="30" cy="14" r="1.9" fill="#F6FAFD" fillOpacity="0.65" />
    </svg>
  )
}
