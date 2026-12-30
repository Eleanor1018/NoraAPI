import { useMemo, useState } from 'react'
import { ChevronRight, Plus, Search, X } from 'lucide-react'
import { FilterSelect } from '@/components/FilterSelect'
import { RunnerAccountCard } from '@/components/RunnerAccountCard'
import { WorkerStatusBadges } from '@/components/WorkerStatusBadges'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { formatCount, isWorkerSeatPaused } from '@/lib/format'
import { isAccountStale, providerName, providerNames } from '@/lib/runner-account'

const providers = [
  { label: '全部提供方', value: '*' },
  ...Object.entries(providerNames).map(([value, label]) => ({ label, value })),
]

const states = [
  { value: '*', label: '全部状态' },
  { value: 'verified', label: '已核验' },
  { value: 'unconfirmed', label: '待核验' },
  { value: 'login_required', label: '需登录' },
  { value: 'mismatch', label: '账号不符' },
  { value: 'limited', label: '额度受限' },
  { value: 'paused', label: '订阅暂停' },
  { value: 'draining', label: '排空' },
  { value: 'stale', label: '数据已过期' },
  { value: 'offline', label: '离线' },
  { value: 'unknown', label: '未知' },
]

function matchesState(filter: string, worker: WorkerStatus, seat?: SeatStatus) {
  switch (filter) {
    case '*': return true
    case 'offline': return !worker.online
    case 'stale': return isAccountStale(worker)
    case 'draining': return worker.draining
    case 'paused': return isWorkerSeatPaused(worker, seat)
    case 'limited': return worker.account?.limited
    default: return filter === (worker.account?.login ?? 'unknown')
  }
}

interface Props {
  workers: WorkerStatus[]
  seats: SeatStatus[]
  onInspect: (id: string) => void
  onDrain: (worker: WorkerStatus, draining: boolean) => void
  onAdd: () => void
}

export function AccountsSection({ workers, seats, onInspect, onDrain, onAdd }: Props) {
  const [search, setSearch] = useState('')
  const [provider, setProvider] = useState('*')
  const [state, setState] = useState('*')
  const seatMap = useMemo(() => new Map(seats.map((seat) => [seat.id, seat])), [seats])
  const subscriptions = useMemo(
    () => workers.filter((worker) => worker.auth_mode === 'subscription'),
    [workers],
  )
  const query = search.trim().toLowerCase()
  const visible = useMemo(() => subscriptions.filter((worker) => {
    if (provider !== '*' && worker.provider !== provider) return false
    if (!matchesState(state, worker, seatMap.get(worker.seat))) return false
    if (!query) return true
    return [worker.id, ...worker.models, worker.seat, providerName(worker.provider), worker.account?.plan]
      .some((field) => field?.toLowerCase().includes(query))
  }), [subscriptions, query, provider, state, seatMap])

  return (
    <section aria-label="订阅实例" className="space-y-4">
      <div className="flex flex-wrap items-center gap-2.5">
        <div className="relative min-w-0 flex-1 sm:max-w-[280px]">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            aria-label="搜索订阅实例"
            placeholder="搜索实例、席位、模型或套餐"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            className="rounded-full bg-card pr-8 pl-9"
          />
          {search && (
            <Button
              variant="ghost"
              size="icon"
              aria-label="清空搜索"
              onClick={() => setSearch('')}
              className="absolute top-1/2 right-1 size-7 -translate-y-1/2"
            >
              <X className="size-4" />
            </Button>
          )}
        </div>
        <div className="grid w-full grid-cols-2 gap-2 max-sm:order-1 sm:w-auto">
          <FilterSelect label="筛选提供方" value={provider} options={providers} onValueChange={setProvider} />
          <FilterSelect label="筛选状态" value={state} options={states} onValueChange={setState} />
        </div>
        {visible.length < subscriptions.length && (
          <span className="text-xs text-muted-foreground tabular-nums max-sm:order-2">
            {formatCount(visible.length)} / {formatCount(subscriptions.length)}
          </span>
        )}
        <Button size="sm" className="ml-auto h-9 px-4 text-xs" onClick={onAdd}>
          <Plus className="size-4" /> 接入订阅
        </Button>
      </div>
      {visible.length === 0 && (
        <Card className="py-12 text-center text-sm text-muted-foreground">
          {subscriptions.length ? '无匹配结果' : '暂无订阅实例'}
        </Card>
      )}
      <div className="grid gap-4 @2xl/content:grid-cols-2 @6xl/content:grid-cols-3">
        {visible.map((worker) => (
          <Card key={worker.id} role="article" aria-label={worker.id} className="min-w-0 gap-4 rounded-3xl p-4 sm:p-5">
            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <h2 className="truncate font-mono text-sm font-semibold" title={worker.id}>{worker.id}</h2>
                <WorkerStatusBadges worker={worker} seat={seatMap.get(worker.seat)} />
              </div>
              <div className="flex gap-3 text-xs text-muted-foreground">
                <span className="max-w-1/2 shrink-0 truncate" title={worker.seat}>席位 {worker.seat}</span>
                {!worker.model_checks && worker.models.length === 1 && (
                  <span className="truncate font-mono" title={worker.models[0]}>{worker.models[0]}</span>
                )}
              </div>
            </div>
            <RunnerAccountCard worker={worker} />
            <div className="mt-auto flex items-center justify-end gap-2">
              <Button
                variant="outline"
                size="sm"
                aria-label={`${worker.draining ? '恢复' : '排空'} ${worker.id}`}
                className="text-xs"
                onClick={() => onDrain(worker, !worker.draining)}
              >
                {worker.draining ? '恢复' : '排空'}
              </Button>
              <Button
                aria-label={`查看 ${worker.id} 详情`}
                variant="secondary"
                size="sm"
                className="text-xs"
                onClick={() => onInspect(worker.id)}
              >
                详情 <ChevronRight className="size-3.5" />
              </Button>
            </div>
          </Card>
        ))}
      </div>
    </section>
  )
}
