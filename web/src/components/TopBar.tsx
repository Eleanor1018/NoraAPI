import { LogOut, RefreshCw, Timer } from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import type { PollIntervalMs } from '@/hooks/useGatewayConsole'
import { formatClockTime, formatSyncRelative } from '@/lib/format'
import { cn } from '@/lib/utils'

interface TopBarProps {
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
  { value: '5000', label: '每 5 秒' },
  { value: '10000', label: '每 10 秒' },
  { value: '30000', label: '每 30 秒' },
  { value: '0', label: '暂停自动' },
]

export function TopBar({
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
    ? '同步中…'
    : hasError
      ? '同步异常'
      : formatSyncRelative(lastSyncedAt, nowMs)

  return (
    <header className="sticky top-0 z-30 border-b border-outline-variant/65 bg-surface/88 backdrop-blur-md">
      <div className="mx-auto flex max-w-[1360px] items-center justify-between gap-3 px-4 py-3 sm:px-6 lg:px-8">
        <div className="flex min-w-0 items-center gap-3">
          <BrandMark size="sm" />
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-base font-semibold tracking-tight text-on-surface">
              NoraAPI
            </span>
            <Badge variant="default" className="hidden sm:inline-flex">
              控制面
            </Badge>
          </div>
        </div>

        <div className="flex items-center gap-2 sm:gap-2.5">
          <Tooltip>
            <TooltipTrigger asChild>
              <div
                className={cn(
                  'hidden items-center gap-2 rounded-full px-3 py-1.5 text-xs font-medium tabular-nums md:inline-flex',
                  hasError
                    ? 'bg-error-container text-on-error-container'
                    : 'bg-surface-container text-on-surface-variant',
                )}
              >
                <span
                  aria-hidden="true"
                  className={cn(
                    'h-2 w-2 rounded-full',
                    hasError
                      ? 'bg-error'
                      : isRefreshing
                        ? 'animate-pulse bg-info'
                        : 'bg-success',
                  )}
                />
                <span>{syncLabel}</span>
              </div>
            </TooltipTrigger>
            <TooltipContent>
              最近成功同步时间：{formatClockTime(lastSyncedAt)}
            </TooltipContent>
          </Tooltip>

          <Select
            value={String(pollIntervalMs)}
            onValueChange={(value) => {
              const numeric = Number(value)
              if (
                numeric === 5000 ||
                numeric === 10000 ||
                numeric === 30000 ||
                numeric === 0
              ) {
                onPollIntervalChange(numeric)
              }
            }}
          >
            <SelectTrigger
              aria-label="自动刷新间隔"
              className="h-9 w-[108px] bg-surface-container-low/80 px-3 sm:w-[116px]"
            >
              <span className="flex items-center gap-1.5 truncate">
                <Timer className="h-3.5 w-3.5 shrink-0 text-on-surface-variant" />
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

          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                variant="outline"
                size="sm"
                onClick={onRefresh}
                disabled={isRefreshing}
                aria-label="立即刷新网关状态"
                className="h-9 px-3 sm:px-3.5"
              >
                <RefreshCw
                  className={cn('h-3.5 w-3.5', isRefreshing && 'animate-spin')}
                />
                <span className="hidden sm:inline">刷新</span>
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              立即刷新（最近同步 {formatClockTime(lastSyncedAt)}）
            </TooltipContent>
          </Tooltip>

          <Button
            variant="tonal"
            size="sm"
            onClick={onSignOut}
            aria-label="退出登录并清除内存令牌"
            className="h-9 px-3 sm:px-3.5"
          >
            <LogOut className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">退出登录</span>
          </Button>
        </div>
      </div>
    </header>
  )
}
