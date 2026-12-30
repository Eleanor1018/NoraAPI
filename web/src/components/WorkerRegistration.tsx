import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import type { GatewayConsoleState } from '@/hooks/useGatewayConsole'
import { ApiError, type WorkerStatus } from '@/lib/api'
import { modelInputError, parseModelNames } from '@/lib/runner-account'

export type RegistrationActions = Pick<GatewayConsoleState, 'updateRegistration' | 'retireRegistration'>

interface Props extends RegistrationActions {
  worker: WorkerStatus
  onRetired: () => void
}

type Action = 'edit' | 'retire'

export function WorkerRegistration({ worker, updateRegistration, retireRegistration, onRetired }: Props) {
  const [draft, setDraft] = useState<{ action: Action; revision: number } | null>(null)
  const [names, setNames] = useState('')
  const [rotate, setRotate] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState<{ token?: string } | null>(null)
  const [copied, setCopied] = useState(false)
  const revision = worker.runner_revision
  if (!revision) return null

  const ready = worker.draining && worker.active === 0
  const stale = !ready || draft?.revision !== revision
  const retiring = draft?.action === 'retire'
  const models = parseModelNames(names)
  const changed = models.length !== worker.models.length || models.some(m => !worker.models.includes(m))
  const validation = !retiring && modelInputError(models)
  const disabled = busy || stale || !!validation || (!retiring && !changed && !rotate)

  function open(action: Action) {
    if (!revision || !ready) return
    setNames(worker.models.join(', '))
    setDraft({ action, revision })
    setRotate(false)
    setError('')
    setCopied(false)
  }

  function close() {
    setDraft(null)
    setSaved(null)
  }

  async function save() {
    if (!draft || disabled) return
    setError('')
    setBusy(true)
    try {
      if (retiring) {
        await retireRegistration(worker.id, draft.revision)
        onRetired()
        return
      }
      const token = await updateRegistration(worker.id, {
        revision: draft.revision,
        models: changed ? models : undefined,
        rotate_token: rotate || undefined,
      })
      setSaved({ token })
    } catch (err) {
      setError(err instanceof ApiError && err.status === 409
        ? '实例状态冲突，请刷新后重试'
        : '未能确认变更结果，请核对实例状态')
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      {ready && (
        <div className="flex items-center justify-between gap-2 rounded-2xl border p-3">
          <Button variant="ghost" size="sm" className="text-destructive" onClick={() => open('retire')}>退役实例</Button>
          <Button variant="secondary" size="sm" onClick={() => open('edit')}>编辑注册信息</Button>
        </div>
      )}
      <Dialog open={!!draft} onOpenChange={open => { if (!open && !busy && !saved?.token) close() }}>
        <DialogContent showCloseButton={!busy && !saved?.token}>
          <DialogHeader>
            <DialogTitle>{saved ? '注册信息已更新' : retiring ? '确认退役实例？' : '编辑注册信息'}</DialogTitle>
            <DialogDescription className="break-all">
              {worker.id}
              {saved && ' 仍在排空，请同步更新 Runner 后再恢复调度。'}
              {retiring && ' 将从网关移除，旧令牌随即失效。'}
            </DialogDescription>
          </DialogHeader>
          {saved ? (
            <>
              {saved.token && (
                <div className="space-y-2">
                  <p className="text-sm font-medium">新 Runner Token 仅显示一次</p>
                  <div className="flex items-center gap-2 rounded-xl bg-muted p-3">
                    <code className="min-w-0 flex-1 text-xs break-all select-all">{saved.token}</code>
                    {navigator.clipboard && (
                      <Button
                        variant="outline" size="sm"
                        onClick={() => void navigator.clipboard.writeText(saved.token!).then(
                          () => setCopied(true), () => setError('请手动复制令牌'),
                        )}
                      >
                        {copied ? <Check /> : <Copy />}{copied ? '已复制' : '复制'}
                      </Button>
                    )}
                  </div>
                  {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
                </div>
              )}
              <DialogFooter>
                <Button onClick={close}>{saved.token ? '已保存令牌' : '完成'}</Button>
              </DialogFooter>
            </>
          ) : (
            <>
              {!retiring && (
                <fieldset disabled={busy || stale} className="min-w-0 space-y-4">
                  <label className="block space-y-2 text-sm font-medium">
                    <span>授权模型</span>
                    <Input
                      placeholder="多个模型用逗号分隔" value={names} aria-invalid={!!validation}
                      onChange={event => setNames(event.target.value)}
                    />
                  </label>
                  <label className="flex items-center gap-2 text-sm">
                    <input
                      className="size-4 accent-primary" type="checkbox" checked={rotate}
                      onChange={event => setRotate(event.target.checked)}
                    />
                    轮换 Runner Token，旧令牌立即失效
                  </label>
                </fieldset>
              )}
              {!busy && (stale || error || validation) && (
                <p role="alert" className="text-sm text-destructive">
                  {stale ? '实例状态已变更，请重新打开' : error || validation}
                </p>
              )}
              <DialogFooter>
                <Button variant="outline" disabled={busy} onClick={close}>取消</Button>
                <Button variant={retiring ? 'destructive' : 'default'} disabled={disabled} onClick={save}>
                  {busy ? '处理中…' : retiring ? '确认退役' : '保存变更'}
                </Button>
              </DialogFooter>
            </>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
