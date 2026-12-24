import { Database, LogOut, RefreshCw } from 'lucide-react'
import { Header } from '@/components/layout/header'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import type { StorageMode } from '@/lib/api'
import { formatStorageMode } from '@/lib/format'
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
        {storage ? (
          <Badge
            variant="secondary"
            title={`存储：${formatStorageMode(storage)}`}
            className="h-6 max-w-[82px] @max-md/content:hidden shrink-0 gap-1 border border-primary/10 bg-secondary/70 px-2 text-[11px] font-medium text-secondary-foreground/90 @2xl/content:max-w-none @2xl/content:px-2.5"
          >
            <Database className="hidden size-3 shrink-0 opacity-80 @2xl/content:inline" />
            <span className="truncate">{formatStorageMode(storage)}</span>
          </Badge>
        ) : null}
      </div>

      <div className="ml-auto flex shrink-0 items-center gap-1.5 @2xl/content:gap-2">
        <Button
          variant="outline"
          size="sm"
          onClick={onRefresh}
          disabled={isRefreshing}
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
