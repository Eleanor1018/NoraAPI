import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertCircle, AlertTriangle, RefreshCw } from 'lucide-react'
import { AccountsSection } from '@/components/AccountsSection'
import { ChannelsSection } from '@/components/ChannelsSection'
import { AddBackendDialog } from '@/components/AddBackendDialog'
import { ResumeDialog, type PauseTarget } from '@/components/ResumeDialog'
import { DrainConfirmDialog, type DrainActionTarget } from '@/components/DrainConfirmDialog'
import { KeysSection } from '@/components/KeysSection'
import { SeatsSection } from '@/components/SeatsSection'
import { StatusToast, type ToastNotice } from '@/components/StatusToast'
import { TopBar } from '@/components/TopBar'
import { WorkerDetailSheet } from '@/components/WorkerDetailSheet'
import { WorkersSection } from '@/components/WorkersSection'
import { AppSidebar, type ConsoleRoute } from '@/components/layout/app-sidebar'
import { Main } from '@/components/layout/main'
import { LoadBoundary } from '@/components/LoadBoundary'
import { RequestsSection } from '@/components/requests/RequestsSection'
import { Button } from '@/components/ui/button'
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { GatewayConsoleState } from '@/hooks/useGatewayConsole'
import type {
  ApiKeyStatus,
  CreateBackendInput,
  CreateKeyInput,
  CreateSeatInput,
  GatewayStatus,
  WorkerStatus,
} from '@/lib/api'
import type { MetricsWindow } from '@/lib/time-range'
import { activeKeyCount } from '@/lib/key-policy'
import { providerName } from '@/lib/runner-account'
import { focusMain } from '@/lib/focus'
import { cn } from '@/lib/utils'

const Dashboard = lazy(() => import('@/components/metrics/Dashboard'))

const ROUTE_TITLES: Record<ConsoleRoute, string> = {
  overview: '概览',
  operations: '运维监控',
  workers: '工作实例',
  accounts: '账号与订阅',
  channels: '渠道与模型',
  seats: '席位',
  keys: '项目与密钥',
  requests: '使用日志',
}

function parseRouteFromHash(hash: string): ConsoleRoute {
  const cleaned = hash.replace(/^#\/?/, '').split('?')[0]?.trim().toLowerCase()
  return Object.hasOwn(ROUTE_TITLES, cleaned) ? (cleaned as ConsoleRoute) : 'overview'
}

function routeToHash(route: ConsoleRoute): string {
  return route === 'overview' ? '#/' : `#/${route}`
}

interface ConsoleShellProps {
  gateway: GatewayConsoleState
  status: GatewayStatus
}

export default function ConsoleShell({ gateway, status }: ConsoleShellProps) {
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
  const [metricsRange, setMetricsRange] = useState<MetricsWindow>('1h')
  const [logRange, setLogRange] = useState<MetricsWindow | 'all'>('all')
  const [resumeTarget, setResumeTarget] = useState<PauseTarget | null>(null)
  const [selectedSeat, setSelectedSeat] = useState<string>('*')
  const [inspectedWorkerId, setInspectedWorkerId] = useState<string | null>(null)
  const [drainTarget, setDrainTarget] = useState<DrainActionTarget | null>(null)
  const [newChannel, setNewChannel] = useState('')
  const [addBackend, setAddBackend] = useState<'all' | 'subscription' | null>(null)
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

  useEffect(() => {
    const original = document.title
    document.title = `${ROUTE_TITLES[route]} - NoraAPI`
    // Signing in, or following a link inside the old page, removes the focused element.
    if (document.activeElement === document.body) focusMain()
    return () => {
      document.title = original
    }
  }, [route])

  const navigate = useCallback((next: ConsoleRoute) => {
    setLogRange('all')
    setRoute(next)
    const nextHash = routeToHash(next)
    if (window.location.hash !== nextHash) {
      window.location.hash = nextHash
    }
  }, [])

  const fromDashboard = useCallback((next: ConsoleRoute) => {
    navigate(next)
    if (next === 'requests') setLogRange(metricsRange)
    if (next === 'workers') setSelectedSeat('*')
  }, [metricsRange, navigate])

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
      // Failures stay until dismissed or replaced.
      if (tone === 'error') return
      toastTimerRef.current = window.setTimeout(() => {
        setToastNotice((current) => (current?.id === id ? null : current))
        toastTimerRef.current = null
      }, 6000)
    },
    [clearToastTimer],
  )

  useEffect(() => {
    return () => {
      clearToastTimer()
    }
  }, [clearToastTimer])

  const handleSignOut = useCallback(() => {
    navigate('overview')
    gatewaySignOut()
  }, [gatewaySignOut, navigate])

  const handleSelectSeat = useCallback(
    (seatId: string) => {
      setSelectedSeat(seatId)
      navigate('workers')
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
      if (input.kind === 'api') {
        setNewChannel(created.id)
        showToast(`渠道 ${created.id} 已保存，待验证`)
      } else {
        showToast(`已创建后端 ${created.id}`, 'success')
      }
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

  const pausedSeats = status.seats.filter((s) => s.paused)
  const pauses = pausedSeats.flatMap((seat) => {
    const providers = seat.paused_providers.length ? seat.paused_providers : [undefined]
    return providers.map((provider) => ({
      id: seat.id,
      provider,
      label: `席位 ${seat.id} 的 ${provider ? providerName(provider) : 'Runner'} 订阅`,
    }))
  })

  return (
    <TooltipProvider>
      <SidebarProvider>
        <a
          href="#main"
          onClick={(event) => {
            // The hash belongs to the router.
            event.preventDefault()
            focusMain()
          }}
          className="fixed top-3 left-3 z-50 -translate-y-20 rounded-full bg-primary px-4 py-2 text-sm font-medium text-primary-foreground focus:translate-y-0"
        >
          跳到主要内容
        </a>
        <AppSidebar
          activeRoute={route}
          onNavigate={navigate}
          workerCount={status.workers.length}
          seatCount={status.seats.length}
          keyCount={activeKeyCount(status)}
          pausedSeatCount={pausedSeats.length}
        />

        <SidebarInset className="min-w-0 bg-background @container/content">
          <TopBar
            title={ROUTE_TITLES[route]}
            storage={status.storage}
            isRefreshing={gateway.isRefreshing}
            onRefresh={() => void gateway.refresh()}
            onSignOut={handleSignOut}
          />

          <Main id="main" className="space-y-6 outline-none sm:space-y-7">
            {gateway.refreshError ? (
              <div
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-destructive/25 bg-destructive/[0.07] px-4 py-3 text-sm text-destructive shadow-[0_1px_2px_rgba(179,38,30,0.04)]"
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <AlertCircle className="size-4 shrink-0" />
                  <span className="break-words">{gateway.refreshError}</span>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => { if (!gateway.isRefreshing) void gateway.refresh() }}
                  aria-disabled={gateway.isRefreshing}
                  className="border-destructive/30 bg-card text-destructive hover:bg-destructive/10 hover:text-destructive"
                >
                  <RefreshCw className={cn('size-3.5', gateway.isRefreshing && 'animate-spin')} />
                  重试
                </Button>
              </div>
            ) : null}

            {pauses.map(({ id, provider, label }) => (
              <div
                key={`${id}/${provider}`}
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-500/25 bg-amber-500/[0.08] px-4 py-3 text-sm text-amber-900 shadow-[0_1px_2px_rgba(217,119,6,0.04)] dark:text-amber-200"
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <AlertTriangle className="size-4 shrink-0 text-amber-600 dark:text-amber-400" />
                  <span className="break-all">{label}已暂停</span>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  className="border-amber-500/35 bg-card text-amber-900 hover:bg-amber-500/15 dark:text-amber-200"
                  onClick={() => setResumeTarget({ id, provider, label })}
                >
                  {provider ? '恢复订阅' : '恢复席位'}
                </Button>
              </div>
            ))}

            {(route === 'overview' || route === 'operations') && (
              <LoadBoundary title="看板加载失败" resetKey={route}>
                <Suspense fallback={<div role="status" aria-label="加载统计" className="h-36 animate-pulse rounded-3xl bg-muted" />}>
                  <Dashboard
                    page={route}
                    range={metricsRange}
                    setRange={setMetricsRange}
                    status={status}
                    syncedAt={gateway.lastSyncedAt}
                    queryMetrics={gateway.queryMetrics}
                    onNavigate={fromDashboard}
                    onInspect={setInspectedWorkerId}
                  />
                </Suspense>
              </LoadBoundary>
            )}
            {route === 'workers' && status.channels.some((c) => c.id === newChannel && c.state === 'pending') && (
              <Button variant="secondary" className="max-w-full" onClick={() => navigate('channels')}>
                <span className="shrink-0">验证渠道</span>
                <span className="truncate font-mono">{newChannel}</span>
              </Button>
            )}
            {route === 'workers' && (
              <WorkersSection
                workers={status.workers}
                seats={status.seats}
                pendingCount={status.pending.length}
                selectedSeat={selectedSeat}
                onSeatChange={setSelectedSeat}
                onInspectWorker={setInspectedWorkerId}
                onRequestDrainAction={handleRequestDrainAction}
                onOpenAddBackend={() => setAddBackend('all')}
              />
            )}

            {route === 'channels' && (
              <ChannelsSection
                status={status}
                onSave={handleCreateBackend}
                onInspect={setInspectedWorkerId}
                onActivate={handleActivateBackend}
                onAddBackend={() => setAddBackend('all')}
                onChange={async (input) => {
                  const result = await gateway.changeChannel(input)
                  if (input.action === 'test') {
                    const passed = result.check?.passed
                    showToast(passed ? '试调用通过' : '试调用失败', passed ? 'success' : 'error')
                  } else {
                    showToast(input.action === 'enable' ? '渠道已启用' : '渠道已下线')
                  }
                  return result
                }}
              />
            )}

            {route === 'accounts' && (
              <AccountsSection
                workers={status.workers}
                seats={status.seats}
                onInspect={setInspectedWorkerId}
                onDrain={handleRequestDrainAction}
                onAdd={() => setAddBackend('subscription')}
              />
            )}

            {route === 'seats' ? (
              <SeatsSection
                seats={status.seats}
                workers={status.workers}
                onSelectSeat={handleSelectSeat}
                onCreateSeat={handleCreateSeat}
                onUpdateCapacity={async (input) => {
                  await gateway.updateSeatCapacity(input)
                  showToast(`已将席位 ${input.id} 的并发上限调至 ${input.capacity}`)
                }}
              />
            ) : null}

            {route === 'keys' ? (
              <KeysSection
                keys={status.keys}
                seats={status.seats}
                projects={status.projects}
                workers={status.workers}
                onUpdateKey={gateway.updateKeyPolicy}
                onSaveProject={gateway.saveProject}
                onCreateKey={handleCreateKey}
                onRevokeKey={handleRevokeKey}
              />
            ) : null}

            {route === 'requests' ? (
              <RequestsSection
                initialRange={logRange}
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
          onTestModel={gateway.testWorkerModel}
          updateRegistration={gateway.updateRegistration}
          retireRegistration={gateway.retireRegistration}
          onSaveScheduling={gateway.updateWorkerScheduling}
          onClose={() => setInspectedWorkerId(null)}
          onRequestDrainAction={handleRequestDrainAction}
        />

        <DrainConfirmDialog
          target={drainTarget}
          liveWorker={liveDrainWorker}
          onClose={() => setDrainTarget(null)}
          onConfirm={handleConfirmDrain}
        />

        <ResumeDialog
          target={resumeTarget}
          onClose={() => setResumeTarget(null)}
          onConfirm={async ({ id, provider, label }) => {
            await gateway.resume(id, provider)
            showToast(`已恢复${label}`)
          }}
        />

        <AddBackendDialog
          open={addBackend !== null}
          defaultSubscription={addBackend === 'subscription'}
          pending={addBackend === 'subscription'
            ? status.pending.filter((worker) => worker.auth_mode === 'subscription')
            : status.pending}
          seats={status.seats}
          onClose={() => setAddBackend(null)}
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
