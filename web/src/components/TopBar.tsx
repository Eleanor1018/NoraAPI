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
  title = '总览',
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
    <Header fixed className="bg-background border-b">
      <div className="flex min-w-0 items-center gap-2">
        <h1 className="truncate text-sm font-semibold sm:text-base">{title}</h1>
        {storage ? (
          <Badge
            variant="outline"
            title={`存储：${formatStorageMode(storage)}`}
            className="h-5 shrink-0 gap-1 px-1.5 text-[11px] font-normal text-muted-foreground"
          >
            <Database className="hidden size-3 sm:inline" />
            <span>{formatStorageMode(storage)}</span>
          </Badge>
        ) : null}
      </div>

      <div className="ml-auto flex shrink-0 items-center gap-1.5 sm:gap-2">
        <Tooltip>
          <TooltipTrigger asChild>
            <div
              className={cn(
                'hidden items-center gap-1.5 px-2 text-xs tabular-nums md:inline-flex',
                hasError ? 'text-destructive' : 'text-muted-foreground',
              )}
            >
              <span
                aria-hidden="true"
                className={cn(
                  'size-2 rounded-full',
                  hasError
                    ? 'bg-destructive'
                    : isRefreshing
                      ? 'animate-pulse bg-amber-500'
                      : 'bg-emerald-500',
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
            className="w-[80px] text-xs sm:w-[96px]"
          >
            <span className="flex items-center gap-1.5 truncate">
              <Timer className="size-3.5 shrink-0 text-muted-foreground" />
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
          className="px-2 sm:px-2.5"
        >
          <RefreshCw className={cn('size-3.5', isRefreshing && 'animate-spin')} />
          <span className="hidden sm:inline">刷新</span>
        </Button>

        <Button
          variant="ghost"
          size="sm"
          onClick={onSignOut}
          aria-label="退出登录"
          className="px-2 sm:px-2.5"
        >
          <LogOut className="size-3.5" />
          <span className="hidden sm:inline">退出登录</span>
        </Button>
      </div>
    </Header>
  )
}
