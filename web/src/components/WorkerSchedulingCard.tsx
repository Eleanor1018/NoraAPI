import { useState, type FormEvent } from 'react'
import { Pencil } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ApiError, type WorkerScheduling, type WorkerStatus } from '@/lib/api'

interface Props {
  worker: WorkerStatus
  onSave: (id: string, policy: WorkerScheduling) => Promise<void>
}

const fields = [
  { key: 'priority', label: '优先级', min: 0, max: 1000, hint: '数值越大越优先' },
  { key: 'weight', label: '权重', min: 1, max: 1000, hint: '同级同负载时的分配权重' },
  { key: 'reserve_percent', label: '余量保护', min: 0, max: 99, hint: '剩余额度百分比，0 关闭' },
] as const

export function WorkerSchedulingCard({ worker, onSave }: Props) {
  const policy = worker.scheduling
  const subscription = worker.auth_mode === 'subscription'
  const [editing, setEditing] = useState<WorkerScheduling | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  // A status poll must neither overwrite a draft nor silently revert another edit.
  const changed = editing && fields.some(({ key }) => editing[key] !== policy[key])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!editing || saving || changed) return
    const data = new FormData(event.currentTarget)
    setSaving(true)
    setError('')
    try {
      await onSave(worker.id, {
        priority: Number(data.get('priority')),
        weight: Number(data.get('weight')),
        reserve_percent: subscription ? Number(data.get('reserve_percent')) : 0,
      })
      setEditing(null)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : '保存失败，请重试')
    } finally {
      setSaving(false)
    }
  }

  return (
    <form
      aria-label="调度策略"
      onSubmit={submit}
      className="rounded-2xl border border-border/80 px-4 py-3 text-sm"
    >
      <div className="flex items-center justify-between">
        <h3 className="font-medium">调度策略</h3>
        {editing ? (
          <div className="flex gap-1">
            <Button type="button" variant="ghost" size="sm" disabled={saving} onClick={() => setEditing(null)}>
              取消
            </Button>
            <Button type="submit" size="sm" disabled={saving || !!changed}>
              {saving ? '保存中…' : '保存'}
            </Button>
          </div>
        ) : (
          <Button
            type="button" variant="ghost" size="sm" className="text-primary"
            aria-label="编辑调度策略" onClick={() => { setError(''); setEditing(policy) }}
          >
            <Pencil className="size-3.5" />编辑
          </Button>
        )}
      </div>
      <div className="mt-2 grid auto-cols-fr grid-flow-col gap-2">
        {fields.map(({ key, label, min, max, hint }) => {
          const reserve = key === 'reserve_percent'
          if (reserve && !subscription) return null
          return (
            <div key={key} title={editing ? undefined : hint} className="min-w-0 space-y-1 text-xs text-muted-foreground">
              <label className="block space-y-1">
                <span className="block">{label}{reserve && editing ? ' (%)' : ''}</span>
                {editing ? (
                  <Input
                    className="px-2 text-foreground tabular-nums"
                    name={key} type="number" required inputMode="numeric" min={min} max={max}
                    aria-describedby={key + '-hint'}
                    disabled={saving} defaultValue={editing[key]}
                  />
                ) : (
                  <span className="block text-base font-medium text-foreground tabular-nums">
                    {reserve ? (policy[key] ? policy[key] + '%' : '关闭') : policy[key]}
                  </span>
                )}
              </label>
              {editing && <p id={key + '-hint'} className="text-[11px] leading-4">{hint}</p>}
            </div>
          )
        })}
      </div>
      {editing && !saving && (changed || error) && (
        <p role="alert" className="mt-2 text-xs break-all text-destructive">
          {changed ? '策略已变更，请取消后重新编辑' : error}
        </p>
      )}
    </form>
  )
}
