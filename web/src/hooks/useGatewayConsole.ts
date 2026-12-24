import { useCallback, useEffect, useRef, useState } from 'react'
import {
  activateWorker as activateWorkerRequest,
  ApiError,
  createApiKey as createApiKeyRequest,
  createBackend as createBackendRequest,
  createSeat as createSeatRequest,
  fetchAuthMode,
  fetchGatewayStatus,
  signInAccount,
  revokeSession,
  type AuthMode,
  isAbortError,
  resumeSeat,
  revokeApiKey as revokeApiKeyRequest,
  setWorkerDrain,
  type CreateBackendInput,
  type CreateKeyInput,
  type CreateSeatInput,
  type GatewayStatus,
  type IssuedApiKey,
} from '@/lib/api'
import { fetchMetrics, type MetricsWindow, type Metrics } from '@/lib/metrics'
import { fetchRequestPage, type RequestPage, type RequestView } from '@/lib/requests'

export type PollIntervalMs = 5000 | 10000 | 30000 | 0

export interface GatewayConsoleState {
  authMode: AuthMode | null
  authenticated: boolean
  status: GatewayStatus | null
  lastSyncedAt: Date | null
  isSigningIn: boolean
  signInError: string | null
  sessionNotice: string | null
  isRefreshing: boolean
  refreshError: string | null
  pollIntervalMs: PollIntervalMs
  nowMs: number
  setPollIntervalMs: (interval: PollIntervalMs) => void
  signIn: (account: string, password: string) => Promise<boolean>
  signOut: () => void
  clearSignInError: () => void
  refresh: () => Promise<void>
  resume: (id: string, provider?: string) => Promise<void>
  updateWorkerDrain: (workerId: string, draining: boolean) => Promise<void>
  activateWorker: (workerId: string) => Promise<void>
  createSeat: (input: CreateSeatInput) => Promise<void>
  createKey: (input: CreateKeyInput) => Promise<IssuedApiKey>
  revokeKey: (id: string) => Promise<void>
  createBackend: (input: CreateBackendInput) => Promise<{ id: string }>
  queryMetrics: (window: MetricsWindow, signal: AbortSignal) => Promise<Metrics>
  queryRequests: (view: RequestView, signal: AbortSignal) => Promise<RequestPage>
}

export function useGatewayConsole(): GatewayConsoleState {
  const [authMode, setAuthMode] = useState<AuthMode | null>(null)
  // Bearer credentials live only in memory for this page.
  const [token, setToken] = useState<string | null>(null)
  const [status, setStatus] = useState<GatewayStatus | null>(null)
  const [lastSyncedAt, setLastSyncedAt] = useState<Date | null>(null)
  const [isSigningIn, setIsSigningIn] = useState(false)
  const [signInError, setSignInError] = useState<string | null>(null)
  const [sessionNotice, setSessionNotice] = useState<string | null>(null)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const [refreshError, setRefreshError] = useState<string | null>(null)
  const [pollIntervalMs, setPollIntervalMs] = useState<PollIntervalMs>(5000)
  const [nowMs, setNowMs] = useState<number>(() => Date.now())

  const tokenRef = useRef<string | null>(null)
  const authEpochRef = useRef<number>(0)
  const mutation = useRef<AbortController | null>(null)
  const activeFetchRef = useRef<AbortController | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    let retry: number | undefined
    const load = async () => {
      try {
        const mode = await fetchAuthMode(controller.signal)
        if (controller.signal.aborted) return
        setAuthMode(mode)
        setSignInError(null)
      } catch {
        if (controller.signal.aborted) return
        setSignInError('暂时无法连接，正在重试…')
        retry = window.setTimeout(load, 3000)
      }
    }
    void load()
    return () => {
      controller.abort()
      window.clearTimeout(retry)
    }
  }, [])

  const evictSession = useCallback((notice: string | null) => {
    authEpochRef.current += 1
    mutation.current?.abort()
    activeFetchRef.current?.abort()
    activeFetchRef.current = null
    tokenRef.current = null
    setToken(null)
    setStatus(null)
    setLastSyncedAt(null)
    setIsRefreshing(false)
    setRefreshError(null)
    setSignInError(null)
    setSessionNotice(notice)
  }, [])

  const signOut = useCallback(() => {
    const current = tokenRef.current
    evictSession(null)
    const epoch = authEpochRef.current
    if (authMode === 'account' && current) {
      void revokeSession(current).catch(() => {
        if (authEpochRef.current === epoch) setSessionNotice('本机已退出，未能确认服务器会话撤销。')
      })
    }
  }, [authMode, evictSession])

  const clearSignInError = useCallback(() => {
    setSignInError(null)
  }, [])

  const signIn = useCallback(async (account: string, password: string): Promise<boolean> => {
    if (!authMode || !password || (authMode === 'account' && !account.trim())) return false

    activeFetchRef.current?.abort()
    const controller = new AbortController()
    activeFetchRef.current = controller
    const epoch = ++authEpochRef.current

    setIsSigningIn(true)
    setSignInError(null)
    setSessionNotice(null)

    let session: string | null = null
    try {
      if (authMode === 'account') {
        session = await signInAccount(account.trim(), password, controller.signal)
      }
      const bearer = session ?? password.trim()
      const snapshot = await fetchGatewayStatus(bearer, controller.signal)
      if (authEpochRef.current !== epoch) {
        return false
      }
      tokenRef.current = bearer
      setToken(bearer)
      session = null
      setStatus(snapshot)
      setLastSyncedAt(new Date())
      setNowMs(Date.now())
      setRefreshError(null)
      return true
    } catch (error) {
      if (isAbortError(error) || authEpochRef.current !== epoch) {
        return false
      }
      if (error instanceof ApiError) {
        setSignInError(error.message)
      } else {
        setSignInError('登录失败，请稍后重试。')
      }
      return false
    } finally {
      if (session) void revokeSession(session).catch(() => {})
      if (activeFetchRef.current === controller) {
        activeFetchRef.current = null
        if (authEpochRef.current === epoch) {
          setIsSigningIn(false)
        }
      }
    }
  }, [authMode])

  const refresh = useCallback(async (): Promise<void> => {
    const activeToken = tokenRef.current
    if (!activeToken) return

    activeFetchRef.current?.abort()
    const controller = new AbortController()
    activeFetchRef.current = controller
    const epoch = authEpochRef.current

    setIsRefreshing(true)

    try {
      const snapshot = await fetchGatewayStatus(activeToken, controller.signal)
      if (authEpochRef.current !== epoch) return
      setStatus(snapshot)
      setLastSyncedAt(new Date())
      setNowMs(Date.now())
      setRefreshError(null)
    } catch (error) {
      if (isAbortError(error) || authEpochRef.current !== epoch) {
        return
      }
      if (error instanceof ApiError && error.kind === 'auth') {
        evictSession('登录已过期')
        return
      }
      if (error instanceof ApiError) {
        setRefreshError(error.message)
      } else {
        setRefreshError('刷新网关状态失败，请检查网络连接。')
      }
    } finally {
      if (activeFetchRef.current === controller) {
        activeFetchRef.current = null
        if (authEpochRef.current === epoch) {
          setIsRefreshing(false)
        }
      }
    }
  }, [evictSession])

  const change = useCallback(
    async <T,>(send: (key: string, signal: AbortSignal) => Promise<T>): Promise<T> => {
      const activeToken = tokenRef.current
      if (!activeToken) {
        throw new ApiError('当前未登录，请重新登录。', { kind: 'auth', status: 401 })
      }
      const epoch = authEpochRef.current

      const controller = new AbortController()
      if (mutation.current) throw new ApiError('操作进行中', { kind: 'http' })
      mutation.current = controller
      try {
        const result = await send(activeToken, controller.signal)
        if (authEpochRef.current === epoch) await refresh()
        if (authEpochRef.current !== epoch) throw new DOMException('Signed out', 'AbortError')
        return result
      } catch (error) {
        if (authEpochRef.current === epoch && error instanceof ApiError && error.kind === 'auth') {
          evictSession('登录已过期')
        }
        throw error
      } finally {
        if (mutation.current === controller) mutation.current = null
      }
    },
    [evictSession, refresh],
  )

  // Periodic background polling (paused while tab is hidden; immediately refreshes on return).
  useEffect(() => {
    if (!token || pollIntervalMs === 0) return

    const timerId = window.setInterval(() => {
      if (document.visibilityState === 'visible' && !activeFetchRef.current) {
        void refresh()
      }
    }, pollIntervalMs)

    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible' && !activeFetchRef.current) {
        void refresh()
      }
    }

    document.addEventListener('visibilitychange', onVisibilityChange)

    return () => {
      window.clearInterval(timerId)
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  }, [token, pollIntervalMs, refresh])

  // Lightweight 1-second UI clock for relative heartbeat & sync labels while visible.
  useEffect(() => {
    if (!token) return

    const clockId = window.setInterval(() => {
      if (document.visibilityState === 'visible') {
        setNowMs(Date.now())
      }
    }, 1000)

    return () => {
      window.clearInterval(clockId)
    }
  }, [token])

  // Abort pending requests on unmount.
  useEffect(() => {
    return () => {
      activeFetchRef.current?.abort()
      mutation.current?.abort()
    }
  }, [])

  const updateWorkerDrain = useCallback(
    (id: string, draining: boolean) =>
      change((key, signal) => setWorkerDrain(key, id, draining, signal)),
    [change],
  )

  const activateWorker = useCallback(
    (id: string) => change((key, signal) => activateWorkerRequest(key, id, signal)),
    [change],
  )

  const createSeat = useCallback(
    (input: CreateSeatInput) => change((key, signal) => createSeatRequest(key, input, signal)),
    [change],
  )

  const createKey = useCallback(
    (input: CreateKeyInput) => change((key, signal) => createApiKeyRequest(key, input, signal)),
    [change],
  )

  const revokeKey = useCallback(
    (id: string) => change((key, signal) => revokeApiKeyRequest(key, id, signal)),
    [change],
  )

  const createBackend = useCallback(
    (input: CreateBackendInput) =>
      change((key, signal) => createBackendRequest(key, input, signal)),
    [change],
  )

  const resume = useCallback(
    (id: string, provider?: string) => change((key, signal) => resumeSeat(key, id, signal, provider)),
    [change],
  )

  const query = useCallback(
    async <T,>(read: (token: string) => Promise<T>): Promise<T> => {
      const activeToken = tokenRef.current
      if (!activeToken) {
        throw new ApiError('当前未登录，请重新登录。', { kind: 'auth', status: 401 })
      }
      const epoch = authEpochRef.current

      try {
        const data = await read(activeToken)
        if (authEpochRef.current !== epoch) throw new DOMException('Signed out', 'AbortError')
        return data
      } catch (error) {
        if (authEpochRef.current === epoch && error instanceof ApiError && error.kind === 'auth') {
          evictSession('登录已过期')
        }
        throw error
      }
    },
    [evictSession],
  )

  const queryRequests = useCallback(
    (view: RequestView, signal: AbortSignal) => query(key => fetchRequestPage(key, view, signal)),
    [query],
  )
  const queryMetrics = useCallback(
    (window: MetricsWindow, signal: AbortSignal) => query(key => fetchMetrics(key, window, signal)),
    [query],
  )

  return {
    authMode,
    queryMetrics,
    queryRequests,
    resume,
    authenticated: token !== null,
    status,
    lastSyncedAt,
    isSigningIn,
    signInError,
    sessionNotice,
    isRefreshing,
    refreshError,
    pollIntervalMs,
    nowMs,
    setPollIntervalMs,
    signIn,
    signOut,
    clearSignInError,
    refresh,
    updateWorkerDrain,
    activateWorker,
    createSeat,
    createKey,
    revokeKey,
    createBackend,
  }
}
