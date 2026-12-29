import { useState } from 'react'
import { ArrowRight, CheckCircle2, CircleX, Plus, Search } from 'lucide-react'
import { AddBackendDialog } from '@/components/AddBackendDialog'
import { ChannelActionDialog, type ActionTarget } from '@/components/ChannelActionDialog'
import { FilterSelect } from '@/components/FilterSelect'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import type { CreateBackendInput, GatewayStatus } from '@/lib/api'
import type { Channel, ChannelAction } from '@/lib/channels'
import { formatExactTimestamp, formatShortTimestamp, formatWorkerProtocol } from '@/lib/format'
import { cn } from '@/lib/utils'

const states = {
  pending: '待验证', failed: '验证失败', verified: '待启用',
  enabled: '已启用', disabled: '已下线', preconfigured: '待接入',
}
const options = [
  { value: '*', label: '全部状态' },
  ...Object.entries(states).map(([value, label]) => ({ value, label })),
]

interface Props {
  status: GatewayStatus
  onSave: (input: CreateBackendInput) => Promise<void>
  onChange: (input: ChannelAction) => Promise<Channel>
  onInspect: (id: string) => void
  onActivate: (id: string) => Promise<void>
  onAddBackend: () => void
}

export function ChannelsSection({ status, onSave, onChange, onInspect, onActivate, onAddBackend }: Props) {
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState('*')
  const [edit, setEdit] = useState<Channel | null | undefined>()
  const [target, setTarget] = useState<ActionTarget | null>(null)
  const query = search.trim().toLowerCase()
  const visible = status.channels.filter((channel) => {
    if (filter !== '*' && channel.state !== filter) return false
    const { id, provider, seat, models } = channel
    return !query || [id, provider, seat, ...models.flatMap((item) => [item.model, item.upstream_model])]
      .some((value) => value?.toLowerCase().includes(query))
  })
  const workers = new Map(status.workers.map((worker) => [worker.id, worker]))

  return (
    <section aria-label="API 渠道" className="space-y-4">
      <div className="flex flex-wrap items-center gap-2.5">
        <div className="relative min-w-0 flex-1 sm:max-w-[280px]">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input type="search" aria-label="搜索渠道" placeholder="搜索渠道、席位或模型"
            value={search} onChange={(event) => setSearch(event.target.value)}
            className="rounded-full bg-card pl-9" />
        </div>
        <FilterSelect label="筛选渠道状态" value={filter} options={options} onValueChange={setFilter} className="max-sm:order-1" />
        {visible.length < status.channels.length && (
          <span className="text-xs text-muted-foreground tabular-nums max-sm:order-2">
            {visible.length} / {status.channels.length}
          </span>
        )}
        <Button size="sm" className="ml-auto h-9 px-4 text-xs" onClick={() => setEdit(null)}>
          <Plus className="size-4" />新建渠道
        </Button>
      </div>
      {!visible.length && (
        <Card className="py-12 text-center text-sm text-muted-foreground">
          {status.channels.length ? '无匹配结果' : '暂无 API 渠道'}
        </Card>
      )}
      <div className="grid gap-4 @2xl/content:grid-cols-2 @6xl/content:grid-cols-3">
        {visible.map((channel) => {
          const { id, provider, protocol, state, active, capacity, rpm, check } = channel
          const enabled = state === 'enabled'
          const worker = workers.get(id)
          const open = (action: ChannelAction['action']) => setTarget({ channel, action })
          return (
            <Card key={id} role="article" aria-label={id} className="min-w-0 gap-4 rounded-3xl p-4 sm:p-5">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <h2 className="truncate font-mono text-sm font-semibold" title={id}>{id}</h2>
                  <Badge variant="secondary" className={cn(
                    enabled && 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
                    state === 'failed' && 'bg-destructive/10 text-destructive',
                    state === 'disabled' && 'bg-muted text-muted-foreground',
                  )}>{states[state]}</Badge>
                </div>
                <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs break-all text-muted-foreground">
                  <span>席位 {channel.seat}</span>
                  <span>{provider}</span>
                  <span>{formatWorkerProtocol(protocol)}</span>
                </div>
              </div>
              <div className="rounded-2xl bg-muted/50 p-3 text-xs">
                <div className="mb-2 grid grid-cols-[1fr_1.25rem_1fr] gap-2 text-muted-foreground">
                  <span>公开模型</span><span className="col-start-3">上游模型</span>
                </div>
                <div className="max-h-40 space-y-2 overflow-y-auto">
                  {channel.models.map((mapping) => (
                    <div key={mapping.model} className="grid grid-cols-[1fr_1.25rem_1fr] items-center gap-2 font-mono break-all">
                      <span>{mapping.model}</span>
                      {mapping.upstream_model && mapping.upstream_model !== mapping.model ? (
                        <>
                          <ArrowRight className="size-3.5 text-primary/60" />
                          <span>{mapping.upstream_model}</span>
                        </>
                      ) : (
                        <span className="col-start-3 font-sans text-muted-foreground">同名</span>
                      )}
                    </div>
                  ))}
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs tabular-nums">
                <span>并发 {active} / {capacity}</span>
                {rpm > 0 && <span>{rpm} RPM</span>}
                {channel.version === 0 && <span className="text-muted-foreground">静态配置</span>}
                {worker?.draining && <span className="text-muted-foreground">排空中</span>}
                {worker && !worker.healthy && <span className="text-destructive">暂不可用</span>}
              </div>
              {check && (
                <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                  {check.passed
                    ? <CheckCircle2 className="size-3.5 shrink-0 text-emerald-600" />
                    : <CircleX className="size-3.5 shrink-0 text-destructive" />}
                  <span className="truncate" title={check.model}>{check.model}</span>
                  <span className="shrink-0">{check.passed ? '试调用通过' : '试调用失败'}</span>
                  <time className="ml-auto shrink-0" dateTime={check.at} title={formatExactTimestamp(check.at)}>
                    {formatShortTimestamp(check.at)}
                  </time>
                </div>
              )}
              <div className="mt-auto flex flex-wrap justify-end gap-2 [&>button]:text-xs">
                {enabled && <Button size="sm" aria-label={`详情 ${id}`} variant="ghost" onClick={() => onInspect(id)}>详情</Button>}
                {state === 'preconfigured' && <Button size="sm" aria-label={`接入后端 ${id}`} variant="secondary" onClick={onAddBackend}>接入后端</Button>}
                {channel.version > 0 && (
                  <>
                    <Button size="sm" aria-label={`编辑 ${id}`} variant="outline" onClick={() => setEdit(channel)}>编辑</Button>
                    {enabled ? (
                      <Button size="sm" aria-label={`下线 ${id}`} variant="outline" className="text-destructive" onClick={() => open('disable')}>下线</Button>
                    ) : (
                      <Button size="sm" aria-label={`试调用 ${id}`} variant="secondary" onClick={() => open('test')}>试调用</Button>
                    )}
                    {state === 'verified' && <Button size="sm" aria-label={`启用 ${id}`} onClick={() => open('enable')}>启用</Button>}
                  </>
                )}
              </div>
            </Card>
          )
        })}
      </div>
      {edit !== undefined && (
        <AddBackendDialog open channel={edit} pending={[]} seats={status.seats} onClose={() => setEdit(undefined)}
          onActivate={onActivate} onCreate={async (input) => {
            await onSave(input)
            setFilter('*')
            setSearch('')
          }} />
      )}
      {target && <ChannelActionDialog {...target} onChange={onChange} onClose={() => setTarget(null)} />}
    </section>
  )
}
