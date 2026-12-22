import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertCircle, AlertTriangle, RefreshCw } from 'lucide-react'
import { AddBackendDialog } from '@/components/AddBackendDialog'
import { DrainConfirmDialog, type DrainActionTarget } from '@/components/DrainConfirmDialog'
import { KeysSection } from '@/components/KeysSection'
import { OverviewSection } from '@/components/OverviewSection'
import { SeatsSection } from '@/components/SeatsSection'
import { SignInView } from '@/components/SignInView'
import { StatusToast, type ToastNotice } from '@/components/StatusToast'
import { TopBar } from '@/components/TopBar'
import { WorkerDetailSheet } from '@/components/WorkerDetailSheet'
import { WorkersSection } from '@/components/WorkersSection'
import { AppSidebar, type ConsoleRoute } from '@/components/layout/app-sidebar'
import { Main } from '@/components/layout/main'
import { RequestsSection } from '@/components/requests/RequestsSection'
import { Button } from '@/components/ui/button'
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useGatewayConsole } from '@/hooks/useGatewayConsole'
import type {
  ApiKeyStatus,
  CreateBackendInput,
  CreateKeyInput,
  CreateSeatInput,
  WorkerStatus,
} from '@/lib/api'
import { cn } from '@/lib/utils'

const ROUTE_TITLES: Record<ConsoleRoute, string> = {
  overview: '总览',
  workers: '工作实例',
  seats: '席位',
  keys: '密钥',
  requests: '使用日志',
}

function parseRouteFromHash(hash: string): ConsoleRoute {
  const cleaned = hash.replace(/^#\/?/, '').split('?')[0]?.trim().toLowerCase()
  if (cleaned === 'workers') return 'workers'
  if (cleaned === 'seats') return 'seats'
  if (cleaned === 'keys') return 'keys'
  if (cleaned === 'requests') return 'requests'
  return 'overview'
}

function routeToHash(route: ConsoleRoute): string {
  if (route === 'workers') return '#/workers'
  if (route === 'seats') return '#/seats'
  if (route === 'keys') return '#/keys'
  if (route === 'requests') return '#/requests'
  return '#/'
}

export function App() {
  const gateway = useGatewayConsole()
  const {
    signOut: gatewaySignOut,
    updateWorkerDrain,
    activateWorker,
    createBackend,
    createSeat,
    createKey,
    revokeKey,
  } = gateway

  const [route, setRoute] = useState<ConsoleRoute>(() => parseRouteFromHash(window.location.hash))
  const [resuming, setResuming] = useState(false)
  const [selectedSeat, setSelectedSeat] = useState<string>('*')
  const [inspectedWorkerId, setInspectedWorkerId] = useState<string | null>(null)
  const [drainTarget, setDrainTarget] = useState<DrainActionTarget | null>(null)
  const [addBackendOpen, setAddBackendOpen] = useState(false)
  const [toastNotice, setToastNotice] = useState<ToastNotice | null>(null)

  const toastTimerRef = useRef<number | null>(null)
  const toastSeqRef = useRef<number>(0)

  useEffect(() => {
    const onHashChange = () => {
      setRoute(parseRouteFromHash(window.location.hash))
    }
    window.addEventListener('hashchange', onHashChange)
    return () => {
      window.removeEventListener('hashchange', onHashChange)
    }
  }, [])

  const navigate = useCallback((next: ConsoleRoute) => {
    setRoute(next)
    const nextHash = routeToHash(next)
    if (window.location.hash !== nextHash) {
      window.location.hash = nextHash
    }
  }, [])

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
    setSelectedSeat('*')
    setInspectedWorkerId(null)
    setDrainTarget(null)
    setAddBackendOpen(false)
    setToastNotice(null)
    navigate('overview')
    gatewaySignOut()
  }, [clearToastTimer, gatewaySignOut, navigate])

  const handleSelectSeat = useCallback(
    (seatId: string) => {
      setSelectedSeat(seatId)
      if (seatId !== '*') {
        navigate('workers')
      }
    },
    [navigate],
  )

  const handleRequestDrainAction = useCallback((worker: WorkerStatus, targetDraining: boolean) => {
    setDrainTarget({
      workerId: worker.id,
      targetDraining,
      snapshot: worker,
    })
  }, [])

  const handleConfirmDrain = useCallback(
    async (workerId: string, targetDraining: boolean) => {
      await updateWorkerDrain(workerId, targetDraining)
      showToast(targetDraining ? `已开启 ${workerId} 排空` : `已恢复 ${workerId} 调度`, 'success')
    },
    [updateWorkerDrain, showToast],
  )

  const handleActivateBackend = useCallback(
    async (workerId: string) => {
      await activateWorker(workerId)
      showToast(`已接入 ${workerId}`, 'success')
    },
    [activateWorker, showToast],
  )

  const handleCreateBackend = useCallback(
    async (input: CreateBackendInput) => {
      const created = await createBackend(input)
      showToast(`已创建后端 ${created.id}`, 'success')
    },
    [createBackend, showToast],
  )

  const handleCreateSeat = useCallback(
    async (input: CreateSeatInput) => {
      await createSeat(input)
      showToast(`已创建席位 ${input.id}`, 'success')
    },
    [createSeat, showToast],
  )

  const handleCreateKey = useCallback(
    (input: CreateKeyInput) => createKey(input),
    [createKey],
  )

  const handleRevokeKey = useCallback(
    async (key: ApiKeyStatus) => {
      await revokeKey(key.id)
      showToast(`已吊销密钥 ${key.name || key.id}`, 'success')
    },
    [revokeKey, showToast],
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
        mode={gateway.authMode}
        isSubmitting={gateway.isSigningIn}
        error={gateway.signInError}
        sessionNotice={gateway.sessionNotice}
        onSubmit={gateway.signIn}
        onClearError={gateway.clearSignInError}
      />
    )
  }

  const pausedSeats = status.seats.filter((s) => s.paused)
  const activeKeyCount = status.keys.filter((k) => !k.revoked).length

  return (
    <TooltipProvider>
      <SidebarProvider>
        <AppSidebar
          activeRoute={route}
          onNavigate={navigate}
          workerCount={status.workers.length}
          seatCount={status.seats.length}
          keyCount={activeKeyCount}
          pausedSeatCount={pausedSeats.length}
          uptimeSeconds={status.uptime_seconds}
        />

        <SidebarInset className="min-w-0">
          <TopBar
            title={ROUTE_TITLES[route]}
            storage={status.storage}
            lastSyncedAt={gateway.lastSyncedAt}
            nowMs={gateway.nowMs}
            isRefreshing={gateway.isRefreshing}
            hasError={gateway.refreshError !== null}
            pollIntervalMs={gateway.pollIntervalMs}
            onPollIntervalChange={gateway.setPollIntervalMs}
            onRefresh={() => void gateway.refresh()}
            onSignOut={handleSignOut}
          />

          <Main className="space-y-6">
            {gateway.refreshError ? (
              <div
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
              >
                <div className="flex items-center gap-2">
                  <AlertCircle className="size-4 shrink-0" />
                  <span>{gateway.refreshError}</span>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void gateway.refresh()}
                  disabled={gateway.isRefreshing}
                >
                  <RefreshCw className={cn('size-3.5', gateway.isRefreshing && 'animate-spin')} />
                  重试
                </Button>
              </div>
            ) : null}

            {pausedSeats.map((seat) => (
              <div
                key={seat.id}
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm text-amber-900 dark:text-amber-200"
              >
                <div className="flex items-center gap-2">
                  <AlertTriangle className="size-4 shrink-0" />
                  <span>席位 {seat.id} Runner 订阅已暂停</span>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={resuming}
                  onClick={async () => {
                    if (!window.confirm(`确认恢复席位 ${seat.id} 的调度？`)) {
                      return
                    }
                    try {
                      setResuming(true)
                      await gateway.resume(seat.id)
                      showToast(`已恢复席位 ${seat.id}`)
                    } catch (error) {
                      if (!(error instanceof DOMException && error.name === 'AbortError'))
                        showToast('恢复失败，请重试', 'error')
                    } finally {
                      setResuming(false)
                    }
                  }}
                >
                  恢复席位
                </Button>
              </div>
            ))}

            {route === 'overview' && <OverviewSection status={status} />}
            {(route === 'overview' || route === 'workers') && (
              <WorkersSection
                workers={status.workers}
                seats={status.seats}
                pendingCount={status.pending.length}
                nowMs={gateway.nowMs}
                selectedSeat={selectedSeat}
                onSeatChange={setSelectedSeat}
                onInspectWorker={setInspectedWorkerId}
                onRequestDrainAction={handleRequestDrainAction}
                onOpenAddBackend={() => setAddBackendOpen(true)}
              />
            )}

            {route === 'seats' ? (
              <SeatsSection
                seats={status.seats}
                workers={status.workers}
                selectedSeat={selectedSeat}
                onSelectSeat={handleSelectSeat}
                onCreateSeat={handleCreateSeat}
              />
            ) : null}

            {route === 'keys' ? (
              <KeysSection
                keys={status.keys}
                seats={status.seats}
                onCreateKey={handleCreateKey}
                onRevokeKey={handleRevokeKey}
              />
            ) : null}

            {route === 'requests' ? (
              <RequestsSection
                status={status}
                syncedAt={gateway.lastSyncedAt}
                queryRequests={gateway.queryRequests}
              />
            ) : null}
          </Main>
        </SidebarInset>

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

        <AddBackendDialog
          open={addBackendOpen}
          pending={status.pending}
          seats={status.seats}
          onClose={() => setAddBackendOpen(false)}
          onActivate={handleActivateBackend}
          onCreate={handleCreateBackend}
        />

        <StatusToast
          notice={toastNotice}
          onDismiss={() => {
            clearToastTimer()
            setToastNotice(null)
          }}
        />
      </SidebarProvider>
    </TooltipProvider>
  )
}

export default App
