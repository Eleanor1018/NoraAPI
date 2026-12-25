import { useEffect, useState } from 'react'
import { Search } from 'lucide-react'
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
import type { RequestFilters, RequestOutcome } from '@/lib/requests'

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
}

const ALL = '*'
const PROTOCOLS: ApiProtocol[] = ['responses', 'chat_completions', 'anthropic', 'gemini']
const PROTOCOL_OPTIONS = PROTOCOLS.map((value) => ({ value, label: formatWorkerProtocol(value) }))
const OUTCOME_OPTIONS = Object.entries(OUTCOME_LABELS).map(([value, label]) => ({ value, label }))

function FilterSelect({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: string
  options: FilterOption[]
  onChange: (value: string) => void
}) {
  return (
    <Select value={value || ALL} onValueChange={(next) => onChange(next === ALL ? '' : next)}>
      <SelectTrigger
        size="sm"
        aria-label={`${label}筛选`}
        className="w-full min-w-0 [&>span]:truncate"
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
    <div className="relative col-span-2 min-w-0">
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

export function RequestFilterBar({ filters, options, onChange }: RequestFilterBarProps) {
  return (
    <div role="group" aria-label="日志筛选" className="@container">
      <div className="grid grid-cols-2 items-center gap-2 @md:grid-cols-4 @5xl:grid-cols-8">
        <RequestIdInput value={filters.requestId} onChange={onChange} />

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
        />
      </div>
    </div>
  )
}
