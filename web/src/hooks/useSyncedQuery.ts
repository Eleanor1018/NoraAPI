import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, isAbortError } from '@/lib/api'

export function useSyncedQuery<View, Data>(
  view: View,
  syncedAt: Date | null,
  query: (view: View, signal: AbortSignal) => Promise<Data>,
) {
  const [result, setResult] = useState<{ view: View; data: Data } | null>(null)
  const [failure, setFailure] = useState<{ view: View; message: string } | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const activeRef = useRef<AbortController | null>(null)
  const handledSyncRef = useRef(syncedAt)

  const load = useCallback(async () => {
    activeRef.current?.abort()
    const controller = new AbortController()
    activeRef.current = controller
    setIsLoading(true)

    try {
      const data = await query(view, controller.signal)
      if (activeRef.current !== controller) return
      setResult({ view, data })
      setFailure(null)
    } catch (error) {
      if (activeRef.current !== controller || isAbortError(error)) return
      setFailure({
        view,
        message: error instanceof ApiError ? error.message : '加载失败，请稍后重试。',
      })
    } finally {
      if (activeRef.current === controller) {
        activeRef.current = null
        setIsLoading(false)
      }
    }
  }, [query, view])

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
  const data = result && (isCurrent || !error) ? result.data : null

  return {
    data,
    isStale: data !== null && !isCurrent,
    isLoading,
    error,
    reload: () => void load(),
  }
}
