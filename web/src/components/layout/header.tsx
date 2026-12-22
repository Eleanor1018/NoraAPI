import { useEffect, useState } from 'react'
import { cn } from '@/lib/utils'
import { Separator } from '@/components/ui/separator'
import { SidebarTrigger } from '@/components/ui/sidebar'

type HeaderProps = React.HTMLAttributes<HTMLElement> & {
  fixed?: boolean
  ref?: React.Ref<HTMLElement>
}

export function Header({ className, fixed, children, ...props }: HeaderProps) {
  const [offset, setOffset] = useState(0)

  useEffect(() => {
    const onScroll = () => {
      setOffset(document.body.scrollTop || document.documentElement.scrollTop)
    }

    // Add scroll listener to the body
    document.addEventListener('scroll', onScroll, { passive: true })

    // Clean up the event listener on unmount
    return () => document.removeEventListener('scroll', onScroll)
  }, [])

  return (
    <header
      className={cn(
        'z-40 h-16 transition-[box-shadow,border-color,background-color] duration-200',
        fixed && 'header-fixed peer/header sticky top-0 w-[inherit]',
        offset > 8 && fixed
          ? 'border-border bg-background/90 shadow-[0_6px_24px_-12px_rgba(67,33,120,0.14)] backdrop-blur-md'
          : 'shadow-none',
        className
      )}
      {...props}
    >
      <div className="relative flex h-full items-center gap-2 px-3 sm:gap-3 sm:px-6 lg:px-8">
        <SidebarTrigger variant='ghost' className='shrink-0' />
        <Separator orientation='vertical' className='hidden h-5 bg-border/80 sm:block' />
        {children}
      </div>
    </header>
  )
}
