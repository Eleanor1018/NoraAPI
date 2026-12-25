import { lazy, Suspense, useState } from 'react'
import { CalendarRange, Check, ChevronDown } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { LoadBoundary } from '@/components/LoadBoundary'
import { windowMinutes, type FixedRange, type MetricsWindow, type RelativeWindow } from '@/lib/time-range'
import { cn } from '@/lib/utils'

const RangeCalendar = lazy(() => import('@/components/ui/range-calendar'))
const labels = { '15m': '近 15 分钟', '1h': '近 1 小时', '24h': '近 24 小时' }
const boundaries = { since: '开始', until: '结束' }
type Boundary = keyof FixedRange

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

function relativeRange(preset: RelativeWindow, end: number): FixedRange {
  return {
    since: localMinute(new Date(end - windowMinutes[preset] * 60_000)),
    until: localMinute(new Date(end)),
  }
}

function dayOf(stamp: string) {
  return new Date(stamp.slice(0, 10) + 'T12:00')
}

function validationError({ since, until }: FixedRange) {
  for (const value of [since, until]) {
    if (!Number.isFinite(Date.parse(value)) || localMinute(new Date(value)) !== value) return '请选择有效时间'
  }
  return since >= until ? '结束时间须晚于开始时间' : ''
}

function rangeLabel({ since, until }: FixedRange) {
  const start = localMinute(new Date(since))
  const end = localMinute(new Date(until))
  const offset = start.startsWith(String(new Date().getFullYear())) ? 5 : 0
  const sameYear = start.slice(0, 4) === end.slice(0, 4)
  const last = start.slice(0, 10) === end.slice(0, 10) ? 11 : sameYear ? 5 : 0
  return start.slice(offset).replace('T', ' ') + ' – ' + end.slice(last).replace('T', ' ')
}

interface PickerProps {
  value: MetricsWindow
  snapshot: FixedRange | null
  onChange: (value: MetricsWindow) => void
}

export function TimeRangePicker({ value, snapshot, onChange }: PickerProps) {
  const [open, setOpen] = useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button
          variant="outline"
          aria-label="统计时段"
          aria-description={typeof value === 'string' ? labels[value] : rangeLabel(value)}
          className="h-auto min-h-10 max-w-full shrink gap-2.5 px-4 text-[13px]"
        >
          <CalendarRange className="text-primary" aria-hidden />
          {typeof value === 'string' ? (
            <>
              {labels[value]}
              {snapshot && (
                <span className="hidden border-l pl-2.5 font-normal text-muted-foreground tabular-nums @sm/content:inline">
                  {rangeLabel(snapshot)}
                </span>
              )}
            </>
          ) : (
            <span className="text-xs whitespace-normal tabular-nums sm:text-[13px]">{rangeLabel(value)}</span>
          )}
          <ChevronDown className="text-muted-foreground" aria-hidden />
        </Button>
      </DialogTrigger>
      <DialogContent
        className="max-h-[calc(100dvh-1rem)] max-w-[calc(100%-1rem)] gap-3 overflow-y-auto rounded-[28px] p-4 sm:max-w-[25rem] sm:gap-4 sm:p-6"
        aria-describedby={undefined}
      >
        <DialogTitle className="py-1 font-medium">选择统计时段</DialogTitle>
        <RangeEditor
          value={value}
          snapshot={snapshot}
          onChange={(next) => {
            onChange(next)
            setOpen(false)
          }}
        />
      </DialogContent>
    </Dialog>
  )
}

// Keep edits isolated from the gateway's periodic snapshots until the user applies them.
function RangeEditor({ value, snapshot, onChange }: PickerProps) {
  const [end] = useState(() => typeof value === 'string' && snapshot ? Date.parse(snapshot.until) : Date.now())
  const [preset, setPreset] = useState(typeof value === 'string' ? value : null)
  const [draft, setDraft] = useState(() => typeof value === 'string' ? relativeRange(value, end) : value)
  const [active, setActive] = useState<Boundary>('since')
  const [month, setMonth] = useState(() => dayOf(draft.since))
  const error = preset ? '' : validationError(draft)

  function selectPreset(next: keyof typeof labels) {
    const range = relativeRange(next, end)
    setPreset(next)
    setDraft(range)
    setActive('since')
    setMonth(dayOf(range.since))
  }

  function pickDate(day: Date) {
    const date = localMinute(day).slice(0, 10)
    let first = draft.since.slice(0, 10)
    let last = draft.until.slice(0, 10)
    if (active === 'since') {
      first = date
      if (preset || first > last) last = date
    } else {
      last = date
      if (last < first) [first, last] = [last, first]
    }
    setDraft({ since: first + draft.since.slice(10), until: last + draft.until.slice(10) })
    setPreset(null)
    setActive(active === 'since' ? 'until' : 'since')
  }

  return (
    <>
      <div className="flex gap-1.5">
        {(Object.keys(labels) as (keyof typeof labels)[]).map((key) => (
          <button
            type="button"
            key={key}
            aria-pressed={preset === key}
            onClick={() => selectPreset(key)}
            className="flex h-8 flex-1 items-center justify-center gap-1 rounded-lg border text-xs font-medium transition-colors hover:bg-muted aria-pressed:border-transparent aria-pressed:bg-secondary aria-pressed:text-secondary-foreground sm:text-[13px]"
          >
            {preset === key && <Check className="size-3.5" aria-hidden />}
            {labels[key]}
          </button>
        ))}
      </div>
      <div className="grid grid-cols-2 gap-2.5">
        {(Object.keys(boundaries) as Boundary[]).map((key) => (
          <div
            key={key}
            className={cn(
              'min-w-0 rounded-2xl border px-2 py-2 sm:px-3',
              active === key ? 'border-primary bg-primary/5 ring-1 ring-primary' : 'border-transparent bg-muted',
            )}
          >
            <button
              type="button"
              aria-label={boundaries[key] + '日期'}
              aria-pressed={active === key}
              className="flex w-full items-center justify-between gap-1 py-1 text-xs font-medium aria-pressed:text-primary sm:text-[13px]"
              onClick={() => {
                setActive(key)
                setMonth(dayOf(draft[key]))
              }}
            >
              {boundaries[key]}
              <span className="tabular-nums">{draft[key].slice(0, 10)}</span>
            </button>
            <input
              type="time"
              aria-label={boundaries[key] + '时间'}
              className="block h-9 w-full min-w-0 rounded-md bg-transparent text-lg font-medium tabular-nums focus-visible:outline-primary"
              value={draft[key].slice(11)}
              onFocus={() => {
                setActive(key)
                setMonth(dayOf(draft[key]))
              }}
              onChange={(event) => {
                setPreset(null)
                setDraft({ ...draft, [key]: draft[key].slice(0, 11) + event.target.value })
              }}
            />
          </div>
        ))}
      </div>
      <LoadBoundary title="日历加载失败">
        <Suspense fallback={<div className="h-79 animate-pulse rounded-xl bg-muted" />}>
          <RangeCalendar
            from={dayOf(draft.since)}
            to={dayOf(draft.until)}
            month={month}
            onMonthChange={setMonth}
            onPick={pickDate}
          />
        </Suspense>
      </LoadBoundary>
      {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
      <div className="flex justify-end gap-2">
        <DialogClose asChild>
          <Button variant="ghost" className="text-primary">取消</Button>
        </DialogClose>
        <Button disabled={!!error} onClick={() => onChange(preset ?? draft)}>确定</Button>
      </div>
    </>
  )
}
