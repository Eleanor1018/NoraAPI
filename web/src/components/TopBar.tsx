import { LogOut, RefreshCw } from 'lucide-react'
import { Header } from '@/components/layout/header'
import { badgeVariants } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Hint } from '@/components/ui/hint'
import type { StorageMode } from '@/lib/api'
import { cn } from '@/lib/utils'

interface TopBarProps {
  title?: string
  storage: StorageMode | null
  isRefreshing: boolean
  onRefresh: () => void
  onSignOut: () => void
}

export function TopBar({
  title = '概览',
  storage,
  isRefreshing,
  onRefresh,
  onSignOut,
}: TopBarProps) {
  return (
    <Header fixed className="border-b border-border/75 bg-background/85 backdrop-blur-md">
      <div className="flex min-w-0 flex-1 items-center gap-2 @2xl/content:gap-2.5">
        <h1 className="truncate text-[15px] font-semibold tracking-[-0.015em] text-foreground @2xl/content:text-lg">
          {title}
        </h1>
        {storage === 'memory' ? (
          <Hint
            text="重启后，在管理台所做的更改和使用日志会丢失"
            className={cn(
              badgeVariants({ variant: 'outline' }),
              'min-h-6 border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-300',
            )}
          >
            未持久化
          </Hint>
        ) : null}
      </div>

      <div className="ml-auto flex shrink-0 items-center gap-1.5 @2xl/content:gap-2">
        <Button
          variant="outline"
          size="sm"
          onClick={() => { if (!isRefreshing) onRefresh() }}
          aria-disabled={isRefreshing}
          aria-label="刷新"
          className="size-8 px-0 text-xs @2xl/content:h-8 @2xl/content:w-auto @2xl/content:px-3.5"
        >
          <RefreshCw className={cn('size-3.5', isRefreshing && 'animate-spin')} />
          <span className="hidden @2xl/content:inline">刷新</span>
        </Button>

        <Button
          variant="ghost"
          size="sm"
          onClick={onSignOut}
          aria-label="退出登录"
          className="size-8 px-0 text-xs text-muted-foreground hover:text-accent-foreground @2xl/content:h-8 @2xl/content:w-auto @2xl/content:px-3"
        >
          <LogOut className="size-3.5" />
          <span className="hidden @2xl/content:inline">退出登录</span>
        </Button>
      </div>
    </Header>
  )
}
