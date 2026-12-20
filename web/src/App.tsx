import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertCircle, RefreshCw } from 'lucide-react'
import {
  DrainConfirmDialog,
  type DrainActionTarget,
} from '@/components/DrainConfirmDialog'
import { OverviewSection } from '@/components/OverviewSection'
import { SeatsSection } from '@/components/SeatsSection'
import { SignInView } from '@/components/SignInView'
import { StatusToast, type ToastNotice } from '@/components/StatusToast'
import { TopBar } from '@/components/TopBar'
import { WorkerDetailSheet } from '@/components/WorkerDetailSheet'
import { WorkersSection } from '@/components/WorkersSection'
import { Button } from '@/components/ui/button'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useGatewayConsole } from '@/hooks/useGatewayConsole'
import type { WorkerStatus } from '@/lib/api'
import { formatClockTime, formatSyncRelative } from '@/lib/format'
import { cn } from '@/lib/utils'

export function App() {
  const gateway = useGatewayConsole()
  const { signOut: gatewaySignOut, updateWorkerDrain } = gateway

  const [selectedSeat, setSelectedSeat] = useState<string>('all')
  const [inspectedWorkerId, setInspectedWorkerId] = useState<string | null>(null)
  const [drainTarget, setDrainTarget] = useState<DrainActionTarget | null>(null)
  const [toastNotice, setToastNotice] = useState<ToastNotice | null>(null)

  const toastTimerRef = useRef<number | null>(null)
  const toastSeqRef = useRef<number>(0)

  const clearToastTimer = useCallback(() => {
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current)
      toastTimerRef.current = null
    }
  }, [])

  const showToast = useCallback(
    (message: string, tone: ToastNotice['tone'] = 'success') => {
      clearToastTimer()
      const id = ++toastSeqRef.current
      setToastNotice({ id, message, tone })
      toastTimerRef.current = window.setTimeout(() => {
        setToastNotice((current) => (current?.id === id ? null : current))
        toastTimerRef.current = null
      }, 4000)
    },
    [clearToastTimer],
  )

  useEffect(() => {
    return () => {
      clearToastTimer()
    }
  }, [clearToastTimer])

  const handleSignOut = useCallback(() => {
    clearToastTimer()
    setSelectedSeat('all')
    setInspectedWorkerId(null)
    setDrainTarget(null)
    setToastNotice(null)
    gatewaySignOut()
  }, [clearToastTimer, gatewaySignOut])

  const handleRequestDrainAction = useCallback(
    (worker: WorkerStatus, targetDraining: boolean) => {
      setDrainTarget({
        workerId: worker.id,
        targetDraining,
        snapshot: worker,
      })
    },
    [],
  )

  const handleConfirmDrain = useCallback(
    async (workerId: string, targetDraining: boolean) => {
      await updateWorkerDrain(workerId, targetDraining)
      showToast(
        targetDraining
          ? `已开启实例 ${workerId} 排空模式`
          : `已恢复实例 ${workerId} 调度分配`,
        'success',
      )
    },
    [updateWorkerDrain, showToast],
  )

  const status = gateway.status

  const inspectedWorker = useMemo(() => {
    if (!status || !inspectedWorkerId) return null
    return status.workers.find((w) => w.id === inspectedWorkerId) ?? null
  }, [status, inspectedWorkerId])

  const inspectedWorkerSeat = useMemo(() => {
    if (!status || !inspectedWorker) return undefined
    return status.seats.find((s) => s.id === inspectedWorker.seat)
  }, [status, inspectedWorker])

  const liveDrainWorker = useMemo(() => {
    if (!status || !drainTarget) return null
    return status.workers.find((w) => w.id === drainTarget.workerId) ?? null
  }, [status, drainTarget])

  if (!gateway.authenticated || !status) {
    return (
      <SignInView
        isSubmitting={gateway.isSigningIn}
        error={gateway.signInError}
        sessionNotice={gateway.sessionNotice}
        onSubmit={gateway.signIn}
        onClearError={gateway.clearSignInError}
      />
    )
  }

  return (
    <TooltipProvider>
      <div className="flex min-h-dvh flex-col bg-surface text-on-surface">
        <TopBar
          lastSyncedAt={gateway.lastSyncedAt}
          nowMs={gateway.nowMs}
          isRefreshing={gateway.isRefreshing}
          hasError={gateway.refreshError !== null}
          pollIntervalMs={gateway.pollIntervalMs}
          onPollIntervalChange={gateway.setPollIntervalMs}
          onRefresh={() => void gateway.refresh()}
          onSignOut={handleSignOut}
        />

        <main className="md3-rise-in mx-auto w-full max-w-[1360px] flex-1 space-y-6 px-4 py-5 sm:space-y-8 sm:px-6 sm:py-8 lg:px-8">
          {/* Compact Mobile Sync Status Strip */}
          <div className="flex items-center justify-between text-xs text-on-surface-variant md:hidden">
            <div className="flex items-center gap-2 tabular-nums">
              <span
                aria-hidden="true"
                className={cn(
                  'h-2 w-2 rounded-full',
                  gateway.refreshError
                    ? 'bg-error'
                    : gateway.isRefreshing
                      ? 'animate-pulse bg-info'
                      : 'bg-success',
                )}
              />
              <span>
                {gateway.isRefreshing
                  ? '正在同步状态…'
                  : gateway.refreshError
                    ? '最近同步失败'
                    : formatSyncRelative(gateway.lastSyncedAt, gateway.nowMs)}
              </span>
            </div>
            <span className="font-mono text-[11px] tabular-nums">
              {formatClockTime(gateway.lastSyncedAt)}
            </span>
          </div>

          {/* Non-destructive Refresh Error Banner (preserves last known snapshot) */}
          {gateway.refreshError ? (
            <div
              role="alert"
              className="flex flex-col gap-3 rounded-[20px] border border-error/25 bg-error-container/90 px-4 py-3.5 text-on-error-container sm:flex-row sm:items-center sm:justify-between sm:px-5"
            >
              <div className="flex items-start gap-2.5 text-xs leading-relaxed">
                <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
                <div className="space-y-0.5">
                  <p className="font-medium">{gateway.refreshError}</p>
                  <p className="opacity-85 tabular-nums">
                    当前继续展示 {formatClockTime(gateway.lastSyncedAt)} 获取的状态快照。
                  </p>
                </div>
              </div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void gateway.refresh()}
                disabled={gateway.isRefreshing}
                className="h-8.5 shrink-0 self-start border-error/30 bg-surface-container-lowest text-on-error-container hover:bg-surface-container-lowest/90 sm:self-auto"
              >
                <RefreshCw
                  className={cn(
                    'h-3.5 w-3.5',
                    gateway.isRefreshing && 'animate-spin',
                  )}
                />
                重试
              </Button>
            </div>
          ) : null}

          <OverviewSection status={status} />

          {status.seats.filter((s) => s.paused).map((seat) => (
            <div key={seat.id} className="flex flex-wrap items-center justify-between gap-2 rounded-2xl bg-warning-container p-4 text-sm">
              <span>席位 {seat.id} 的上游额度已耗尽。请在额度恢复后重新启用调度。</span>
              <Button variant="outline" onClick={async () => {
                if (!window.confirm(`已确认 ${seat.id} 的额度恢复，重新启用调度？`)) return
                try {
                  await gateway.resume(seat.id)
                  showToast(`已恢复席位 ${seat.id} 的调度`)
                } catch {
                  showToast('恢复失败，请刷新后重试', 'error')
                }
              }}>恢复席位</Button>
            </div>
          ))}

          <SeatsSection
            seats={status.seats}
            workers={status.workers}
            selectedSeat={selectedSeat}
            onSelectSeat={setSelectedSeat}
          />

          <WorkersSection
            workers={status.workers}
            seats={status.seats}
            nowMs={gateway.nowMs}
            selectedSeat={selectedSeat}
            onSeatChange={setSelectedSeat}
            onInspectWorker={setInspectedWorkerId}
            onRequestDrainAction={handleRequestDrainAction}
          />
        </main>

        <footer className="border-t border-outline-variant/55 bg-surface-container-low/45">
          <div className="mx-auto flex max-w-[1360px] flex-wrap items-center justify-between gap-2 px-4 py-4 text-[11px] text-on-surface-variant sm:px-6 lg:px-8">
            <span>NoraAPI 网关控制面 · 仅限运维会话内存鉴权</span>
            <span className="font-mono">
              /admin/api/status · 不展示提示词、平台密钥与实例凭据
            </span>
          </div>
        </footer>

        <WorkerDetailSheet
          workerId={inspectedWorkerId}
          worker={inspectedWorker}
          seat={inspectedWorkerSeat}
          nowMs={gateway.nowMs}
          onClose={() => setInspectedWorkerId(null)}
          onRequestDrainAction={handleRequestDrainAction}
        />

        <DrainConfirmDialog
          target={drainTarget}
          liveWorker={liveDrainWorker}
          onClose={() => setDrainTarget(null)}
          onConfirm={handleConfirmDrain}
        />

        <StatusToast
          notice={toastNotice}
          onDismiss={() => {
            clearToastTimer()
            setToastNotice(null)
          }}
        />
      </div>
    </TooltipProvider>
  )
}

export default App
