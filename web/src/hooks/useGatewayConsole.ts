import { useCallback, useEffect, useRef, useState } from 'react'
import {
  activateWorker as activateWorkerRequest,
  ApiError,
  changeChannel as changeChannelRequest,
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
  setSeatCapacity,
  setWorkerDrain,
  setWorkerScheduling,
  testWorkerModel as testWorkerModelRequest,
  type ModelCheck,
  type RegistrationUpdate,
  updateRegistration as updateRegistrationRequest,
  retireRegistration as retireRegistrationRequest,
  type WorkerScheduling,
  saveProject as saveProjectRequest,
  updateKeyPolicy as updateKeyPolicyRequest,
  type KeyPolicyInput,
  type ProjectInput,
  type CreateBackendInput,
  type CreateKeyInput,
  type CreateSeatInput,
  type SeatCapacityInput,
  type GatewayStatus,
  type IssuedApiKey,
} from '@/lib/api'
import type { Channel, ChannelAction } from '@/lib/channels'
import { fetchMetrics, type Metrics } from '@/lib/metrics'
import type { MetricsWindow } from '@/lib/time-range'
import { fetchRequestPage, type RequestPage, type RequestView } from '@/lib/requests'

const POLL_INTERVAL_MS = 5000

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
  signIn: (account: string, password: string) => Promise<boolean>
  signOut: () => void
  clearSignInError: () => void
  refresh: () => Promise<void>
  resume: (id: string, provider?: string) => Promise<void>
  updateRegistration: (id: string, body: RegistrationUpdate) => Promise<string | undefined>
  retireRegistration: (id: string, revision: number) => Promise<void>
  testWorkerModel: (workerId: string, model: string, revision?: number) => Promise<ModelCheck>
  updateWorkerScheduling: (workerId: string, policy: WorkerScheduling) => Promise<void>
  updateWorkerDrain: (workerId: string, draining: boolean) => Promise<void>
  activateWorker: (workerId: string) => Promise<void>
  createSeat: (input: CreateSeatInput) => Promise<void>
  updateSeatCapacity: (input: SeatCapacityInput) => Promise<void>
  saveProject: (input: ProjectInput) => Promise<string>
  updateKeyPolicy: (id: string, input: KeyPolicyInput) => Promise<void>
  createKey: (input: CreateKeyInput) => Promise<IssuedApiKey>
  revokeKey: (id: string) => Promise<void>
  changeChannel: (input: ChannelAction) => Promise<Channel>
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

  const refresh = useCallback(async (background = false): Promise<void> => {
    const activeToken = tokenRef.current
    if (!activeToken) return

    activeFetchRef.current?.abort()
    const controller = new AbortController()
    activeFetchRef.current = controller
    const epoch = authEpochRef.current

    // Polling must not flash or disable the refresh button every few seconds.
    if (!background) setIsRefreshing(true)

    try {
      const snapshot = await fetchGatewayStatus(activeToken, controller.signal)
      if (authEpochRef.current !== epoch) return
      setStatus(snapshot)
      setLastSyncedAt(new Date())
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

  // Only poll visible tabs and refresh immediately on return.
  useEffect(() => {
    if (!token) return

    const refreshIfVisible = () => {
      if (document.visibilityState === 'visible' && !activeFetchRef.current) {
        void refresh(true)
      }
    }

    const timerId = window.setInterval(refreshIfVisible, POLL_INTERVAL_MS)
    document.addEventListener('visibilitychange', refreshIfVisible)
    return () => {
      window.clearInterval(timerId)
      document.removeEventListener('visibilitychange', refreshIfVisible)
    }
  }, [token, refresh])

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

  const updateRegistration = useCallback(
    (id: string, body: RegistrationUpdate) =>
      change((key, signal) => updateRegistrationRequest(key, id, body, signal)),
    [change],
  )

  const retireRegistration = useCallback(
    (id: string, revision: number) =>
      change((key, signal) => retireRegistrationRequest(key, id, revision, signal)),
    [change],
  )

  const testWorkerModel = useCallback(
    (id: string, model: string, revision?: number) =>
      change((key, signal) => testWorkerModelRequest(key, id, model, signal, revision)),
    [change],
  )

  const updateWorkerScheduling = useCallback(
    (id: string, policy: WorkerScheduling) =>
      change((key, signal) => setWorkerScheduling(key, id, policy, signal)),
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

  const updateSeatCapacity = useCallback(
    async (input: SeatCapacityInput) => {
      try {
        await change((key, signal) => setSeatCapacity(key, input, signal))
      } catch (error) {
        if (error instanceof ApiError && (error.status === 409 || error.status === 404)) {
          void refresh()
        }
        throw error
      }
    },
    [change, refresh],
  )

  const saveProject = useCallback(
    (input: ProjectInput) => change((key, signal) => saveProjectRequest(key, input, signal)),
    [change],
  )

  const updateKeyPolicy = useCallback(
    (id: string, input: KeyPolicyInput) =>
      change((key, signal) => updateKeyPolicyRequest(key, id, input, signal)),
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

  const changeChannel = useCallback(
    (input: ChannelAction) => change((key, signal) => changeChannelRequest(key, input, signal)),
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
    signIn,
    signOut,
    clearSignInError,
    refresh,
    updateWorkerDrain,
    updateWorkerScheduling,
    testWorkerModel,
    updateRegistration,
    retireRegistration,
    activateWorker,
    createSeat,
    updateSeatCapacity,
    saveProject,
    updateKeyPolicy,
    createKey,
    revokeKey,
    createBackend,
    changeChannel,
  }
}
