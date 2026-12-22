import { useEffect, useState } from 'react'
import { Search, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import type { ApiProtocol } from '@/lib/api'
import { formatWorkerProtocol } from '@/lib/format'
import { OUTCOME_LABELS } from '@/lib/request-format'
import {
  hasRequestFilters,
  type RequestFilters,
  type RequestOutcome,
  type RequestTimeRange,
} from '@/lib/requests'
import { cn } from '@/lib/utils'

export interface FilterOption {
  value: string
  label: string
}

export interface RequestFilterOptions {
  seats: FilterOption[]
  models: FilterOption[]
  backends: FilterOption[]
  keys: FilterOption[]
}

interface RequestFilterBarProps {
  filters: RequestFilters
  options: RequestFilterOptions
  onChange: (patch: Partial<RequestFilters>) => void
  onReset: () => void
}

const ALL = '*'
const PROTOCOLS: ApiProtocol[] = ['responses', 'chat_completions', 'anthropic', 'gemini']
const PROTOCOL_OPTIONS = PROTOCOLS.map((value) => ({ value, label: formatWorkerProtocol(value) }))
const OUTCOME_OPTIONS = Object.entries(OUTCOME_LABELS).map(([value, label]) => ({ value, label }))
const RANGE_OPTIONS: Array<{ value: RequestTimeRange; label: string }> = [
  { value: 'all', label: '全部时间' },
  { value: '15m', label: '近 15 分钟' },
  { value: '1h', label: '近 1 小时' },
  { value: '24h', label: '近 24 小时' },
  { value: '7d', label: '近 7 天' },
  { value: 'custom', label: '自定义' },
]

function FilterSelect({
  label,
  value,
  options,
  onChange,
  className,
}: {
  label: string
  value: string
  options: FilterOption[]
  onChange: (value: string) => void
  className?: string
}) {
  return (
    <Select value={value || ALL} onValueChange={(next) => onChange(next === ALL ? '' : next)}>
      <SelectTrigger
        size="sm"
        aria-label={`${label}筛选`}
        className={cn('w-full min-w-0 [&>span]:truncate', className)}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={ALL}>全部{label}</SelectItem>
        {options.map((option) => (
          <SelectItem key={option.value} value={option.value}>
            {option.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function RequestIdInput({
  value,
  onChange,
}: {
  value: string
  onChange: (patch: Partial<RequestFilters>) => void
}) {
  const [draft, setDraft] = useState(value)

  useEffect(() => setDraft(value), [value])

  useEffect(() => {
    const requestId = draft.trim()
    if (requestId === value) return
    const timerId = window.setTimeout(() => onChange({ requestId }), 400)
    return () => window.clearTimeout(timerId)
  }, [draft, value, onChange])

  return (
    <div className="relative col-span-2 min-w-0 @md:col-span-1">
      <Search
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
      />
      <Input
        type="text"
        inputMode="search"
        value={draft}
        onChange={(event) => setDraft(event.target.value)}
        placeholder="请求 ID"
        aria-label="请求 ID 筛选"
        autoComplete="off"
        spellCheck={false}
        className="h-8 pl-8 font-mono text-sm placeholder:font-sans"
      />
    </div>
  )
}

export function RequestFilterBar({ filters, options, onChange, onReset }: RequestFilterBarProps) {
  const [resetCount, setResetCount] = useState(0)

  return (
    <div role="group" aria-label="日志筛选" className="@container">
      <div className="grid grid-cols-2 items-center gap-2 @md:grid-cols-4 @5xl:grid-cols-8">
        <RequestIdInput key={resetCount} value={filters.requestId} onChange={onChange} />

        <Select
          value={filters.range}
          onValueChange={(range) => onChange({ range: range as RequestTimeRange })}
        >
          <SelectTrigger
            size="sm"
            aria-label="时间筛选"
            className="w-full min-w-0 [&>span]:truncate"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {RANGE_OPTIONS.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <FilterSelect
          label="结果"
          value={filters.outcome}
          options={OUTCOME_OPTIONS}
          onChange={(outcome) => onChange({ outcome: outcome as '' | RequestOutcome })}
        />
        <FilterSelect
          label="模型"
          value={filters.model}
          options={options.models}
          onChange={(model) => onChange({ model })}
        />
        <FilterSelect
          label="席位"
          value={filters.seat}
          options={options.seats}
          onChange={(seat) => onChange({ seat })}
        />
        <FilterSelect
          label="后端"
          value={filters.backend}
          options={options.backends}
          onChange={(backend) => onChange({ backend })}
        />
        <FilterSelect
          label="协议"
          value={filters.protocol}
          options={PROTOCOL_OPTIONS}
          onChange={(protocol) => onChange({ protocol: protocol as '' | ApiProtocol })}
        />
        <FilterSelect
          label="密钥"
          value={filters.keyId}
          options={options.keys}
          onChange={(keyId) => onChange({ keyId })}
          className="col-span-2 @md:col-span-1"
        />

        {filters.range === 'custom' ? (
          <div className="col-span-2 grid gap-2 @md:col-span-4 @md:flex @md:items-center @3xl:col-span-3">
            <Input
              type="datetime-local"
              aria-label="开始时间"
              value={filters.since}
              max={filters.until || undefined}
              onChange={(event) => onChange({ since: event.target.value })}
              className="h-8 min-w-0 text-sm @md:flex-1"
            />
            <span aria-hidden="true" className="hidden text-xs text-muted-foreground @md:inline">
              至
            </span>
            <Input
              type="datetime-local"
              aria-label="结束时间"
              value={filters.until}
              min={filters.since || undefined}
              onChange={(event) => onChange({ until: event.target.value })}
              className="h-8 min-w-0 text-sm @md:flex-1"
            />
          </div>
        ) : null}

        {hasRequestFilters(filters) ? (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setResetCount((count) => count + 1)
              onReset()
            }}
            className="h-8 justify-self-start px-2 text-xs text-muted-foreground"
          >
            <X className="size-3.5" />
            重置
          </Button>
        ) : null}
      </div>
    </div>
  )
}
