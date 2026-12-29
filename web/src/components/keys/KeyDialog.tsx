import { useState, type FormEvent } from 'react'
import { SeatPicker } from '@/components/keys/ProjectDialog'
import { Button } from '@/components/ui/button'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import { FieldError, fieldErrorProps, focusField, type FormError } from '@/components/ui/field-error'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import {
  ApiError, type ApiKeyStatus, type CreateKeyInput, type KeyPolicyInput,
  type ProjectStatus, type SeatStatus, type WorkerStatus,
} from '@/lib/api'
import { seatModels } from '@/lib/key-policy'
import { formatWorkerProtocol } from '@/lib/format'
import { formatLocalTime, parseLocalTime } from '@/lib/time-range'

interface KeyDialogProps {
  existing?: ApiKeyStatus
  initialProject?: ProjectStatus
  seats: SeatStatus[]
  projects: ProjectStatus[]
  workers: WorkerStatus[]
  onCreate: (input: CreateKeyInput) => Promise<void>
  onUpdate: (id: string, input: KeyPolicyInput) => Promise<void>
  onClose: () => void
}

export function KeyDialog({
  existing, initialProject, seats, projects, workers, onCreate, onUpdate, onClose,
}: KeyDialogProps) {
  const [seat, setSeat] = useState(existing?.seat ?? initialProject?.seat ?? seats[0]?.id ?? '')
  const [project, setProject] = useState(existing?.project ?? initialProject?.id ?? '')
  const [name, setName] = useState(existing?.name ?? '')
  const [all, setAll] = useState(!existing?.models)
  const [selected, setSelected] = useState(existing?.models ?? [])
  const initialExpiry = existing?.expires_at ? formatLocalTime(new Date(existing.expires_at), 'second') : ''
  const [expiry, setExpiry] = useState(initialExpiry)
  const [concurrency, setConcurrency] = useState(String(existing?.max_concurrency || ''))
  const [rpm, setRpm] = useState(String(existing?.rpm || ''))
  const [error, setError] = useState<FormError | null>(null)
  const [saving, setSaving] = useState(false)
  const available = seatModels(workers, seat)
  const missing = selected.filter(m => !available.some(w => w.model === m))
  const owner = projects.find(p => p.id === project && p.seat === seat)
  const canSubmit = !saving && name.trim() && seat && (existing || !project || (owner && !owner.paused))
    && (all || selected.length > 0)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!canSubmit) return
    const policy: KeyPolicyInput = {}
    if (expiry !== initialExpiry) {
      const date = parseLocalTime(expiry)
      if (expiry && !date) {
        setError({ field: 'expiry', message: '请选择有效的本地时间' })
        focusField('expiry')
        return
      }
      if (date && date.getTime() <= Date.now()) {
        setError({ field: 'expiry', message: '请选择未来的到期时间' })
        focusField('expiry')
        return
      }
      policy.expires_at = date?.toISOString() ?? ''
    }
    if (Number(rpm) !== (existing?.rpm ?? 0)) policy.rpm = Number(rpm)
    if (Number(concurrency) !== (existing?.max_concurrency ?? 0)) policy.max_concurrency = Number(concurrency)
    if (all && existing?.models) policy.all_models = true
    if (!all && (!existing?.models || selected !== existing.models)) policy.models = selected
    setSaving(true)
    setError(null)
    try {
      if (!existing) await onCreate({ name: name.trim(), seat, project, ...policy })
      else if (Object.keys(policy).length) await onUpdate(existing.id, policy)
      onClose()
    } catch (err) {
      setError({ message: err instanceof ApiError && err.status === 400
        ? '请核对到期时间、模型和限额'
        : err instanceof ApiError ? err.message : '保存失败，请重试' })
      setSaving(false)
    }
  }

  return (
    <Dialog open onOpenChange={open => { if (!open && !saving) onClose() }}>
      <DialogContent showCloseButton={!saving} className="max-h-[90svh] grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{existing ? '编辑权限' : '新建密钥'}</DialogTitle>
          <DialogDescription className={existing ? 'break-all' : 'sr-only'}>
            {existing ? `${name}，席位 ${seat}` : '设置密钥归属、模型和限额'}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="min-w-0 space-y-4">
          <fieldset disabled={saving} className="min-w-0 space-y-4">
            {!existing && (
              <>
                <div className="space-y-1.5">
                  <label htmlFor="key-name" className="text-sm font-medium">名称</label>
                  <Input id="key-name" value={name} onChange={e => setName(e.target.value)}
                    placeholder="例如 MacBook Pro" maxLength={80} autoComplete="off" />
                </div>
                <div className="grid grid-cols-2 gap-3">
                  <SeatPicker seats={seats} value={seat} onChange={id => {
                    setSeat(id)
                    setProject('')
                    setSelected([])
                  }} />
                  <div className="min-w-0 space-y-1.5">
                    <label htmlFor="key-project" className="text-sm font-medium">项目</label>
                    <Select value={project || '-'} onValueChange={id => setProject(id === '-' ? '' : id)}>
                      <SelectTrigger id="key-project" aria-label="项目" className="w-full"><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectItem value="-">未分组</SelectItem>
                        {projects.filter(p => p.seat === seat).map(p =>
                          <SelectItem key={p.id} value={p.id} disabled={p.paused}>
                            {p.name}{p.paused ? '（已暂停）' : ''}
                          </SelectItem>,
                        )}
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              </>
            )}
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-sm font-medium">模型权限</h3>
                <div className="flex gap-1 rounded-full bg-muted p-1" role="group" aria-label="模型权限">
                  {['跟随席位', '指定模型'].map((label, i) => (
                    <Button key={label} type="button" size="sm" className="h-7 text-xs"
                      aria-pressed={all === !i} variant={all === !i ? 'default' : 'ghost'}
                      onClick={() => setAll(i === 0)}>{label}</Button>
                  ))}
                </div>
              </div>
              <div className="max-h-40 divide-y overflow-y-auto rounded-xl border px-3">
                {available.map(w => (
                  <label key={w.model} className="flex items-center gap-2 py-2 text-sm">
                    {!all && <input type="checkbox" className="accent-primary" aria-label={w.model}
                      checked={selected.includes(w.model)}
                      onChange={e => setSelected(e.target.checked
                        ? [...selected, w.model] : selected.filter(m => m !== w.model))} />}
                    <span className="min-w-0 flex-1 break-all">{w.model}</span>
                    <span className="text-xs text-muted-foreground">{formatWorkerProtocol(w.protocol)}</span>
                    <span className={w.auth_mode === 'subscription' ? 'text-xs text-primary' : 'text-xs text-amber-700'}>
                      {w.auth_mode === 'subscription' ? '订阅' : '按量'}
                    </span>
                  </label>
                ))}
                {!available.length && <div className="py-3 text-center text-xs text-muted-foreground">暂无公开模型</div>}
                {!all && missing.map(m => (
                  <label key={m} className="flex items-center gap-2 py-2 text-sm text-muted-foreground">
                    <input type="checkbox" checked className="accent-primary"
                      onChange={() => setSelected(selected.filter(item => item !== m))} />
                    {m}（已下线）
                  </label>
                ))}
              </div>
              {all && <p className="text-xs text-muted-foreground">包含此席位今后新增的模型</p>}
            </div>
            <div className="space-y-1.5">
              <label htmlFor="expiry" className="text-sm font-medium">到期时间</label>
              <span className="ml-2 text-xs text-muted-foreground">留空则长期有效</span>
              <Input {...fieldErrorProps('expiry', error)} type="datetime-local" step="1" value={expiry} onChange={e => {
                setExpiry(e.target.value)
                setError(null)
              }} />
              <FieldError id="expiry" error={error} />
            </div>
            <div className="grid grid-cols-2 gap-3">
              <label className="space-y-1.5 text-sm font-medium">最大并发
                <Input type="number" min={0} max={65536} value={concurrency} placeholder="不限"
                  onChange={e => setConcurrency(e.target.value)} />
              </label>
              <label className="space-y-1.5 text-sm font-medium">每分钟请求数
                <Input type="number" min={0} max={10000000} value={rpm} placeholder="不限"
                  onChange={e => setRpm(e.target.value)} />
              </label>
            </div>
          </fieldset>
          <FieldError error={error} />
          <DialogFooter>
            <Button type="button" variant="outline" disabled={saving} onClick={onClose}>取消</Button>
            <Button type="submit" disabled={!canSubmit}>{existing ? '保存' : '创建'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
