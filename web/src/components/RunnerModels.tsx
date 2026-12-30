import { useState } from 'react'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { ApiError, type WorkerStatus } from '@/lib/api'
import { formatExactTimestamp, formatShortTimestamp } from '@/lib/format'
import type { GatewayConsoleState } from '@/hooks/useGatewayConsole'

export interface ModelTrial {
  onTest: GatewayConsoleState['testWorkerModel']
  paused: boolean
}

const resultLabel = { passed: '通过', denied: '拒绝', failed: '失败' }

function listed(worker: WorkerStatus, model: string) {
  return worker.account?.modelListings.get(model)
    ?? (worker.models.length === 1 ? worker.account?.listed : undefined)
}

function unavailable(worker: WorkerStatus, model: string, paused: boolean) {
  if (paused) return '订阅已暂停'
  if (worker.draining) return '实例已排空'
  if (!worker.online) return '实例已离线'
  if (!worker.healthy || worker.account?.login !== 'verified' || worker.account.limited) return '账号不可用'
  if (worker.busy) return '实例忙碌'
  if (worker.provider === 'antigravity' && !listed(worker, model)) return '模型未列出'
}

export function RunnerModels({ worker, trial }: { worker: WorkerStatus; trial?: ModelTrial }) {
  const [target, setTarget] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const reason = target && trial && unavailable(worker, target, trial.paused)

  async function confirm() {
    if (!target || busy || !trial || reason || !worker.models.includes(target)) return
    setBusy(true)
    try {
      await trial.onTest(worker.id, target, worker.runner_revision)
      setTarget('')
    } catch (err) {
      setError(err instanceof ApiError && err.status === 409
        ? '实例状态已变更，请稍后再试'
        : '未能确认试调结果，请先查看最新状态')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="mt-3 border-t border-primary/10 pt-3 text-xs">
      <h4 className="flex flex-wrap justify-between gap-1 text-muted-foreground">
        授权模型
        {!!worker.model_checks?.size && <span>试调记录与模型停派在网关重启后清空</span>}
      </h4>
      <ul aria-label="授权模型" className="max-h-56 divide-y divide-primary/10 overflow-y-auto">
        {worker.models.map(model => {
          const inCatalog = listed(worker, model)
          const check = worker.model_checks?.get(model)
          const blocked = check?.blocked || (worker.provider === 'antigravity' && inCatalog === false)
          const disabled = trial && unavailable(worker, model, trial.paused)
          return (
            <li key={model} className="flex items-center justify-between gap-2 py-2 last:pb-0">
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-x-2">
                  <span className="break-all font-mono font-medium">{model}</span>
                  {blocked && <span className="text-destructive">已停派</span>}
                </div>
                <div className="flex flex-wrap gap-x-2 text-muted-foreground">
                  <span>{inCatalog == null ? '目录未知' : inCatalog ? '目录已列出' : '目录未列出'}</span>
                  {check ? (
                    <time dateTime={check.checked_at} title={formatExactTimestamp(check.checked_at)}>
                      {formatShortTimestamp(check.checked_at)} {resultLabel[check.status]}
                    </time>
                  ) : <span>未验证</span>}
                </div>
              </div>
              {trial && (
                <Button
                  variant="outline" size="sm" className="text-xs text-primary"
                  disabled={busy || !!disabled} title={disabled}
                  aria-label={`${blocked ? '复测' : '试调'} ${model}`}
                  onClick={() => { setError(''); setTarget(model) }}
                >
                  {blocked ? '复测' : '试调'}
                </Button>
              )}
            </li>
          )
        })}
      </ul>
      <AlertDialog open={!!target} onOpenChange={open => { if (!open && !busy) setTarget('') }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>试调模型</AlertDialogTitle>
            <AlertDialogDescription className="break-all">
              在 {worker.id} 上试调 {target}，可能消耗订阅额度。
              {worker.model_checks?.get(target)?.blocked && '通过后将恢复此模型的调度。'}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {!busy && (error || reason) && <p role="alert" className="text-sm text-destructive">{error || reason}</p>}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{error ? '关闭' : '取消'}</AlertDialogCancel>
            {!error && <Button disabled={busy || !!reason} onClick={confirm}>{busy ? '试调中…' : '确认试调'}</Button>}
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
