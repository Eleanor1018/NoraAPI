import { Database, LogOut, RefreshCw, Timer } from 'lucide-react'
import { Header } from '@/components/layout/header'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { PollIntervalMs } from '@/hooks/useGatewayConsole'
import type { StorageMode } from '@/lib/api'
import { formatClockTime, formatStorageMode, formatSyncRelative } from '@/lib/format'
import { cn } from '@/lib/utils'

interface TopBarProps {
  title?: string
  storage: StorageMode | null
  lastSyncedAt: Date | null
  nowMs: number
  isRefreshing: boolean
  hasError: boolean
  pollIntervalMs: PollIntervalMs
  onPollIntervalChange: (interval: PollIntervalMs) => void
  onRefresh: () => void
  onSignOut: () => void
}

const POLL_OPTIONS: Array<{ value: string; label: string }> = [
  { value: '5000', label: '5 秒' },
  { value: '10000', label: '10 秒' },
  { value: '30000', label: '30 秒' },
  { value: '0', label: '手动' },
]

export function TopBar({
  title = '概览',
  storage,
  lastSyncedAt,
  nowMs,
  isRefreshing,
  hasError,
  pollIntervalMs,
  onPollIntervalChange,
  onRefresh,
  onSignOut,
}: TopBarProps) {
  const syncLabel = isRefreshing
    ? '同步中'
    : hasError
      ? '同步异常'
      : formatSyncRelative(lastSyncedAt, nowMs)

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
        <Tooltip>
          <TooltipTrigger asChild>
            <div
              className={cn(
                'hidden h-8 items-center gap-1.5 rounded-full border border-border/75 bg-card px-2.5 text-xs tabular-nums shadow-control @4xl/content:inline-flex',
                hasError
                  ? 'border-destructive/30 bg-destructive/[0.06] text-destructive'
                  : 'text-muted-foreground',
              )}
            >
              <span
                aria-hidden="true"
                className={cn(
                  'size-2 rounded-full',
                  hasError
                    ? 'bg-destructive ring-2 ring-destructive/20'
                    : isRefreshing
                      ? 'animate-pulse bg-amber-500 ring-2 ring-amber-500/20'
                      : 'bg-emerald-500 ring-2 ring-emerald-500/20',
                )}
              />
              <span>{syncLabel}</span>
            </div>
          </TooltipTrigger>
          <TooltipContent>{formatClockTime(lastSyncedAt)}</TooltipContent>
        </Tooltip>

        <Select
          value={String(pollIntervalMs)}
          onValueChange={(value) => {
            const numeric = Number(value)
            if (numeric === 5000 || numeric === 10000 || numeric === 30000 || numeric === 0) {
              onPollIntervalChange(numeric)
            }
          }}
        >
          <SelectTrigger
            size="sm"
            aria-label="自动刷新间隔"
            className="h-8 min-w-[72px] gap-1 rounded-full border-border/85 bg-card px-2 text-xs @2xl/content:min-w-[104px] @2xl/content:px-3"
          >
            <span className="flex items-center gap-1.5">
              <Timer className="hidden size-3.5 shrink-0 text-primary/75 @2xl/content:block" />
              <SelectValue />
            </span>
          </SelectTrigger>
          <SelectContent align="end">
            {POLL_OPTIONS.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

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
