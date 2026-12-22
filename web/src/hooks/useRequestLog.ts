import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, isAbortError } from '@/lib/api'
import type { RequestPage, RequestView } from '@/lib/requests'

export type QueryRequests = (view: RequestView, signal: AbortSignal) => Promise<RequestPage>

interface RequestLogState {
  data: RequestPage | null
  isStale: boolean
  isLoading: boolean
  error: string | null
  reload: () => void
}

export function useRequestLog(
  view: RequestView,
  syncedAt: Date | null,
  queryRequests: QueryRequests,
): RequestLogState {
  const [result, setResult] = useState<{ view: RequestView; page: RequestPage } | null>(null)
  const [failure, setFailure] = useState<{ view: RequestView; message: string } | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const activeRef = useRef<AbortController | null>(null)
  const handledSyncRef = useRef(syncedAt)

  const load = useCallback(async () => {
    activeRef.current?.abort()
    const controller = new AbortController()
    activeRef.current = controller
    setIsLoading(true)

    try {
      const page = await queryRequests(view, controller.signal)
      if (activeRef.current !== controller) return
      setResult({ view, page })
      setFailure(null)
    } catch (error) {
      if (activeRef.current !== controller || isAbortError(error)) return
      setFailure({
        view,
        message: error instanceof ApiError ? error.message : '加载使用日志失败，请稍后重试。',
      })
    } finally {
      if (activeRef.current === controller) {
        activeRef.current = null
        setIsLoading(false)
      }
    }
  }, [queryRequests, view])

  useEffect(() => {
    void load()
    return () => {
      activeRef.current?.abort()
      activeRef.current = null
    }
  }, [load])

  // Follow the console's own sync cadence. A sync never aborts an in-flight query,
  // otherwise responses slower than the poll interval would never land.
  useEffect(() => {
    if (handledSyncRef.current === syncedAt) return
    handledSyncRef.current = syncedAt
    if (!activeRef.current) void load()
  }, [syncedAt, load])

  const isCurrent = result?.view === view
  const error = failure?.view === view ? failure.message : null
  const data = result && (isCurrent || !error) ? result.page : null

  return {
    data,
    isStale: data !== null && !isCurrent,
    isLoading,
    error,
    reload: () => void load(),
  }
}
