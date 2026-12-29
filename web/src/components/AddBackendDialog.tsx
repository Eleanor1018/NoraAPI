import { useEffect, useRef, useState, type FormEvent } from 'react'
import { AlertTriangle, Check, Copy, Eye, EyeOff, RefreshCw, X } from 'lucide-react'
import { ChannelModels, mappingFieldId } from '@/components/ChannelModels'
import type { Channel, ModelMapping } from '@/lib/channels'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { FieldError, fieldErrorProps, focusField, type FormError } from '@/components/ui/field-error'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  ApiError,
  isAbortError,
  type ApiProtocol,
  type CreateBackendInput,
  type RunnerAuthMode,
  type RunnerProvider,
  type SeatStatus,
  type WorkerKind,
  type WorkerStatus,
} from '@/lib/api'
import {
  formatCount,
  formatWorkerConnection,
  formatWorkerKind,
  formatWorkerProtocol,
  formatWorkerRpm,
} from '@/lib/format'
import { providerNames, requiresSubscription } from '@/lib/runner-account'
import { moveSelection } from '@/lib/focus'
import { cn } from '@/lib/utils'

interface AddBackendDialogProps {
  open: boolean
  channel?: Channel | null
  defaultSubscription?: boolean
  pending: WorkerStatus[]
  seats: SeatStatus[]
  onClose: () => void
  onActivate: (workerId: string) => Promise<void>
  onCreate: (input: CreateBackendInput) => Promise<void>
}

type DialogTab = 'pending' | 'create'
type RunnerConnection = 'http' | 'reverse'

interface IssuedRunnerToken {
  id: string
  seat: string
  token: string
}

const IDENTIFIER_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/

const RUNNER_PROVIDERS = Object.keys(providerNames)

const API_PROTOCOLS: Array<{ value: ApiProtocol; label: string }> = [
  { value: 'responses', label: 'Responses' },
  { value: 'chat_completions', label: 'Chat Completions' },
  { value: 'anthropic', label: 'Claude Messages' },
  { value: 'gemini', label: 'Gemini' },
]

const BASE_URL_SUGGESTIONS: Record<ApiProtocol, string> = {
  responses: 'https://api.openai.com/v1',
  chat_completions: 'https://api.openai.com/v1',
  anthropic: 'https://api.anthropic.com/v1',
  gemini: 'https://generativelanguage.googleapis.com/v1beta',
}

const KNOWN_BASE_URL_SUGGESTIONS = new Set<string>(Object.values(BASE_URL_SUGGESTIONS))

function generateRunnerToken(): string {
  const bytes = new Uint8Array(32)
  window.crypto.getRandomValues(bytes)
  let binary = ''
  for (const byte of bytes) {
    binary += String.fromCharCode(byte)
  }
  return window.btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

function isValidSecretChars(value: string): boolean {
  if (!value) return false
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i)
    if (code < 0x21 || code > 0x7e) return false
  }
  return true
}

function validateRunnerOrigin(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed || /[\s?#\\]/.test(trimmed)) return null
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (!parsed.hostname || parsed.username || parsed.password) return null
    if (parsed.search || parsed.hash) return null
    if (parsed.pathname !== '' && parsed.pathname !== '/') return null
    return parsed.origin
  } catch {
    return null
  }
}

function validateApiBaseUrl(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed || /[\s?#\\]/.test(trimmed)) return null
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (!parsed.hostname || parsed.username || parsed.password) return null
    if (parsed.search || parsed.hash) return null
    const cleanPath = parsed.pathname.replace(/\/+$/, '')
    if (!cleanPath) return null
    return `${parsed.origin}${cleanPath}`
  } catch {
    return null
  }
}

function isKnownBaseUrlSuggestion(raw: string): boolean {
  const normalized = validateApiBaseUrl(raw)
  return normalized !== null && KNOWN_BASE_URL_SUGGESTIONS.has(normalized)
}

function extractApiOrigin(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed || /[\s\\]/.test(trimmed)) return null
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (!parsed.hostname || parsed.username || parsed.password) return null
    return parsed.origin
  } catch {
    return null
  }
}

export function AddBackendDialog({
  open,
  channel,
  defaultSubscription = false,
  pending,
  seats,
  onClose,
  onActivate,
  onCreate,
}: AddBackendDialogProps) {
  const channelMode = channel !== undefined
  const initialTab = !defaultSubscription && pending.length ? 'pending' : 'create'
  const [activeTab, setActiveTab] = useState<DialogTab>(initialTab)
  const [selectedId, setSelectedId] = useState<string | null>(null)

  const [kind, setKind] = useState<WorkerKind>(channelMode ? 'api' : 'runner')
  const [backendId, setBackendId] = useState(channel?.id ?? '')
  const [seatId, setSeatId] = useState(channel?.seat ?? '')
  const [model, setModel] = useState('')
  const runnerModels = model.split(/[,，]/).map(name => name.trim())
  const [runnerProvider, setRunnerProvider] = useState<RunnerProvider>('codex')
  const [authChoice, setAuthChoice] = useState<RunnerAuthMode>()
  const subscriptionOnly = requiresSubscription(runnerProvider)
  const runnerAuth = subscriptionOnly
    ? 'subscription'
    : authChoice ?? (defaultSubscription ? 'subscription' : 'api_key')
  const [runnerConnection, setRunnerConnection] = useState<RunnerConnection>('reverse')
  const [runnerUrl, setRunnerUrl] = useState('')
  const [apiProvider, setApiProvider] = useState(channel?.provider ?? '')
  const [apiProtocol, setApiProtocol] = useState<ApiProtocol>(channel?.protocol ?? 'responses')
  const [baseUrl, setBaseUrl] = useState('')
  const [models, setModels] = useState<ModelMapping[]>(channel?.models ?? [{ model: '' }])
  const [capacityInput, setCapacityInput] = useState(String(channel?.capacity ?? 1))
  const [rpmInput, setRpmInput] = useState(channel?.rpm ? String(channel.rpm) : '')
  const [secret, setSecret] = useState('')
  const [secretGenerated, setSecretGenerated] = useState(false)
  const [showSecret, setShowSecret] = useState(false)
  const [copiedSecret, setCopiedSecret] = useState(false)
  const [issuedRunner, setIssuedRunner] = useState<IssuedRunnerToken | null>(null)

  const [isSubmitting, setIsSubmitting] = useState(false)
  const [formError, setFormError] = useState<FormError | null>(null)
  const submitError = formError?.message
  const setSubmitError = (message: string | null) => setFormError(message ? { message } : null)

  const wasOpenRef = useRef(false)
  const copyTimerRef = useRef<number | null>(null)
  const secretOriginRef = useRef<string | null>(null)

  const clearCopyTimer = () => {
    if (copyTimerRef.current !== null) {
      window.clearTimeout(copyTimerRef.current)
      copyTimerRef.current = null
    }
  }

  useEffect(() => {
    return () => {
      clearCopyTimer()
    }
  }, [])

  useEffect(() => {
    if (open && !wasOpenRef.current) {
      wasOpenRef.current = true
      setActiveTab(initialTab)
      // Preselect once on open. Polling must never switch the activation target.
      setSelectedId(pending.length === 1 ? pending[0].id : null)
      setSeatId(channel?.seat ?? seats[0]?.id ?? '')
      setSubmitError(null)
    } else if (!open && wasOpenRef.current) {
      wasOpenRef.current = false
      clearCopyTimer()
      secretOriginRef.current = null
      setSelectedId(null)
      setKind('runner')
      setBackendId('')
      setSeatId('')
      setModel('')
      setRunnerProvider('codex')
      setAuthChoice(undefined)
      setRunnerConnection('reverse')
      setRunnerUrl('')
      setApiProvider('')
      setApiProtocol('responses')
      setBaseUrl('')
      setModels([{ model: '' }])
      setCapacityInput('1')
      setRpmInput('')
      setSecret('')
      setSecretGenerated(false)
      setShowSecret(false)
      setCopiedSecret(false)
      setIssuedRunner(null)
      setIsSubmitting(false)
      setSubmitError(null)
    }
  }, [open, initialTab, seats, channel, pending])

  useEffect(() => {
    if (!open || seats.length === 0) return
    setSeatId((current) => (current && seats.some((s) => s.id === current) ? current : seats[0].id))
  }, [open, seats])

  const selectedWorker = pending.find((w) => w.id === selectedId) ?? null
  const showTabs = pending.length > 0 || activeTab === 'pending'
  const suggestedBaseUrl = BASE_URL_SUGGESTIONS[apiProtocol]

  const clearSecretState = () => {
    clearCopyTimer()
    setSecret('')
    setSecretGenerated(false)
    setShowSecret(false)
    setCopiedSecret(false)
    secretOriginRef.current = null
  }

  const handleClose = () => {
    clearSecretState()
    setIssuedRunner(null)
    onClose()
  }

  const handleKindChange = (nextKind: WorkerKind) => {
    if (nextKind === kind || isSubmitting) return
    clearSecretState()
    setKind(nextKind)
    setSubmitError(null)
  }

  const handleApiProtocolChange = (nextProtocol: ApiProtocol) => {
    if (nextProtocol === apiProtocol || isSubmitting) return
    clearSecretState()
    setApiProtocol(nextProtocol)
    if (isKnownBaseUrlSuggestion(baseUrl)) {
      setBaseUrl(BASE_URL_SUGGESTIONS[nextProtocol])
    }
    if (submitError) setSubmitError(null)
  }

  const handleBaseUrlChange = (nextBaseUrl: string) => {
    setBaseUrl(nextBaseUrl)
    if (submitError) setSubmitError(null)
    if (kind !== 'api' || !secret) return

    if (channel && nextBaseUrl !== baseUrl) {
      clearSecretState()
      return
    }
    const nextOrigin = extractApiOrigin(nextBaseUrl)
    if (secretOriginRef.current !== null) {
      if (nextOrigin !== secretOriginRef.current) {
        clearSecretState()
      }
      return
    }
    if (validateApiBaseUrl(nextBaseUrl) !== null) {
      secretOriginRef.current = nextOrigin
    }
  }

  const handleGenerateToken = () => {
    clearCopyTimer()
    setSecret(generateRunnerToken())
    setSecretGenerated(true)
    setCopiedSecret(false)
    secretOriginRef.current = null
    setSubmitError(null)
  }

  const copySecretValue = (value: string) => {
    if (!value || !navigator.clipboard) return
    void navigator.clipboard.writeText(value).then(
      () => {
        clearCopyTimer()
        setCopiedSecret(true)
        copyTimerRef.current = window.setTimeout(() => {
          setCopiedSecret(false)
          copyTimerRef.current = null
        }, 2000)
      },
      () => setCopiedSecret(false),
    )
  }

  const handleActivateConfirm = async () => {
    if (!selectedWorker || isSubmitting) return
    setIsSubmitting(true)
    setSubmitError(null)

    try {
      await onActivate(selectedWorker.id)
      onClose()
    } catch (error) {
      if (isAbortError(error)) {
        onClose()
        return
      }
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          onClose()
          return
        }
        setSubmitError(error.message)
      } else {
        setSubmitError('接入后端失败，请稍后重试。')
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  const fail = (field: string, message: string) => {
    setFormError({ field, message })
    focusField(field)
  }

  const handleCreateSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (isSubmitting) return

    const id = backendId.trim()
    const seat = seatId.trim()

    if (!IDENTIFIER_PATTERN.test(id)) {
      fail('backend-id', 'ID 仅支持字母、数字及 ._-，且需以字母或数字开头')
      return
    }
    if (!seat) {
      fail('backend-seat', '请选择席位')
      return
    }

    let payload: CreateBackendInput

    if (kind === 'runner') {
      if (runnerModels.some(name => !IDENTIFIER_PATTERN.test(name))) {
        fail('backend-model', '公开模型仅支持字母、数字及 ._-，且需以字母或数字开头')
        return
      }
      if (runnerModels.length > 1 && runnerAuth !== 'subscription') {
        fail('backend-model', 'API Key 模式只支持一个公开模型')
        return
      }
      if (runnerModels.length > 32 || new Set(runnerModels).size !== runnerModels.length) {
        fail('backend-model', '最多添加 32 个模型，名称不能重复')
        return
      }
      if (secret.length < 32 || !isValidSecretChars(secret)) {
        fail('backend-secret', 'Runner Token 至少 32 位，且不能包含空白字符')
        return
      }
      let normalizedUrl: string | undefined
      if (runnerConnection === 'http') {
        const origin = validateRunnerOrigin(runnerUrl)
        if (!origin) {
          fail('backend-url', 'Runner 地址需为有效的 http(s) 源地址，不含路径或参数')
          return
        }
        normalizedUrl = origin
      }

      payload = {
        id,
        seat,
        models: runnerModels,
        kind: 'runner',
        provider: runnerProvider,
        auth_mode: runnerAuth,
        protocol: 'responses',
        connection: runnerConnection,
        ...(normalizedUrl ? { url: normalizedUrl } : {}),
        secret,
      }
    } else {
      const provider = apiProvider.trim()
      if (!IDENTIFIER_PATTERN.test(provider)) {
        fail('backend-provider', '提供方仅支持字母、数字及 ._-，且需以字母或数字开头')
        return
      }
      const normalizedBaseUrl = validateApiBaseUrl(baseUrl)
      if (!normalizedBaseUrl && (!channel || baseUrl.trim())) {
        fail('backend-base-url', 'Base URL 需包含版本路径，例如 https://api.openai.com/v1')
        return
      }
      if ((!channel || secret || normalizedBaseUrl || channel.protocol !== apiProtocol) && !isValidSecretChars(secret)) {
        fail('backend-secret', channel ? '更改地址或协议时请重新输入上游密钥' : '上游密钥不能为空且不能包含空白字符')
        return
      }

      const mappings = models.map(({ model, upstream_model }) => ({
        model: model.trim(), upstream_model: upstream_model?.trim() || undefined,
      }))
      const names = new Set<string>()
      for (const [index, mapping] of mappings.entries()) {
        if (!IDENTIFIER_PATTERN.test(mapping.model) || names.has(mapping.model)) {
          fail(mappingFieldId('model', index), '公开模型需为不重复的字母数字标识，可包含 ._-')
          return
        }
        names.add(mapping.model)
        const upstream = mapping.upstream_model ?? mapping.model
        if (upstream.length > 256 || /\s/.test(upstream)) {
          fail(mappingFieldId('upstream-model', index), '上游模型不能包含空白字符且不超过 256 位')
          return
        }
        if (apiProtocol === 'gemini' && (!IDENTIFIER_PATTERN.test(upstream) || upstream.includes('..'))) {
          fail(mappingFieldId('upstream-model', index), '请填写有效的 Gemini 模型名')
          return
        }
      }

      const trimmedCapacity = capacityInput.trim()
      let capacity = 1
      if (trimmedCapacity) {
        if (!/^\d+$/.test(trimmedCapacity)) {
          fail('backend-capacity', '并发上限需为正整数')
          return
        }
        capacity = Number(trimmedCapacity)
        if (!Number.isSafeInteger(capacity) || capacity < 1 || capacity > 65536) {
          fail('backend-capacity', '并发上限需在 1 到 65536 之间')
          return
        }
      }

      const trimmedRpm = rpmInput.trim()
      let rpm: number | undefined
      if (trimmedRpm) {
        if (!/^\d+$/.test(trimmedRpm)) {
          fail('backend-rpm', '速率限制需为非负整数')
          return
        }
        const parsedRpm = Number(trimmedRpm)
        if (!Number.isSafeInteger(parsedRpm) || parsedRpm < 0 || parsedRpm > 10_000_000) {
          fail('backend-rpm', '速率限制需在 0 到 10000000 之间')
          return
        }
        rpm = parsedRpm
      }

      payload = {
        id,
        seat,
        models: mappings,
        version: channel?.version,
        kind: 'api',
        provider,
        protocol: apiProtocol,
        connection: 'direct',
        base_url: normalizedBaseUrl ?? '',
        secret,
        capacity,
        ...(rpm !== undefined ? { rpm } : {}),
      }
    }

    setIsSubmitting(true)
    setSubmitError(null)
    const issuedValue = kind === 'runner' && secretGenerated ? secret : null
    try {
      await onCreate(payload)
      clearSecretState()
      if (!wasOpenRef.current) return
      if (issuedValue) {
        setIssuedRunner({ id, seat, token: issuedValue })
        return
      }
      handleClose()
    } catch (error) {
      if (isAbortError(error)) {
        handleClose()
        return
      }
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          handleClose()
          return
        }
        setSubmitError(error.message)
      } else {
        setSubmitError('创建后端失败，请稍后重试。')
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !isSubmitting) handleClose()
      }}
    >
      <DialogContent
        showCloseButton={issuedRunner !== null || !isSubmitting}
        className="max-h-[85svh] overflow-y-auto"
      >
        {issuedRunner ? (
          <>
            <DialogHeader>
              <DialogTitle>后端已创建</DialogTitle>
              <DialogDescription className="sr-only">新创建的 Runner Token</DialogDescription>
            </DialogHeader>

            <div className="space-y-3">
              <div className="flex items-center gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-300">
                <AlertTriangle className="size-4 shrink-0" />
                <span>仅显示一次，关闭后无法再次查看</span>
              </div>

              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                <span>
                  后端 ID{' '}
                  <strong className="font-mono font-medium text-foreground">
                    {issuedRunner.id}
                  </strong>
                </span>
                <span>
                  席位{' '}
                  <strong className="font-mono font-medium text-foreground">
                    {issuedRunner.seat}
                  </strong>
                </span>
              </div>

              <div className="space-y-1.5">
                <div className="text-xs font-medium text-muted-foreground">Runner Token</div>
                <div className="flex items-center gap-2 rounded-md border border-border bg-muted/50 p-2.5">
                  <code className="min-w-0 flex-1 break-all select-all font-mono text-xs text-foreground">
                    {issuedRunner.token}
                  </code>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => copySecretValue(issuedRunner.token)}
                    className="h-8 shrink-0 gap-1.5 px-2.5 text-xs"
                  >
                    {copiedSecret ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                    {copiedSecret ? '已复制' : '复制'}
                  </Button>
                </div>
              </div>
            </div>

            <DialogFooter>
              <Button type="button" onClick={handleClose}>
                完成
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>{channel ? '编辑渠道' : channelMode ? '新建渠道' : '添加后端'}</DialogTitle>
              {channel ? (
                <DialogDescription>保存后暂停接收新请求，重新试调用并启用后恢复。</DialogDescription>
              ) : (
                <DialogDescription className="sr-only">{channelMode ? '配置 API 连接和模型' : '选择待接入或新建后端'}</DialogDescription>
              )}
            </DialogHeader>

        {showTabs ? (
          <div
            role="tablist"
            onKeyDown={moveSelection}
            aria-label="添加方式"
            className="grid grid-cols-2 rounded-lg bg-muted p-1 text-muted-foreground"
          >
            <button
              type="button"
              role="tab"
              id="backend-tab-pending"
              aria-controls="backend-panel"
              aria-selected={activeTab === 'pending'}
              tabIndex={activeTab === 'pending' ? 0 : -1}
              disabled={isSubmitting}
              onClick={() => {
                setActiveTab('pending')
                setSubmitError(null)
              }}
              className={cn(
                'inline-flex items-center justify-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-all',
                activeTab === 'pending'
                  ? 'bg-background text-foreground shadow-xs'
                  : 'hover:text-foreground',
              )}
            >
              <span>待接入</span>
              {pending.length > 0 ? (
                <span className="rounded bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground tabular-nums">
                  {formatCount(pending.length)}
                </span>
              ) : null}
            </button>
            <button
              type="button"
              role="tab"
              id="backend-tab-create"
              aria-controls="backend-panel"
              aria-selected={activeTab === 'create'}
              tabIndex={activeTab === 'create' ? 0 : -1}
              disabled={isSubmitting}
              onClick={() => {
                setActiveTab('create')
                setSubmitError(null)
              }}
              className={cn(
                'inline-flex items-center justify-center rounded-md px-3 py-1.5 text-sm font-medium transition-all',
                activeTab === 'create'
                  ? 'bg-background text-foreground shadow-xs'
                  : 'hover:text-foreground',
              )}
            >
              新建
            </button>
          </div>
        ) : null}

        <div
          {...(showTabs && { id: 'backend-panel', role: 'tabpanel', 'aria-labelledby': `backend-tab-${activeTab}` })}
          className="grid min-w-0 gap-4"
        >
        {activeTab === 'pending' ? (
          <>
            {pending.length === 0 ? (
              <div className="rounded-md border border-dashed border-border py-8 text-center text-sm text-muted-foreground">
                暂无待接入后端
              </div>
            ) : (
              <div
                role="radiogroup"
                onKeyDown={moveSelection}
                aria-label="待接入后端"
                className="max-h-[50svh] space-y-2 overflow-y-auto"
              >
                {pending.map((item, index) => {
                  const selected = selectedWorker?.id === item.id
                  return (
                    <button
                      key={item.id}
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      tabIndex={selected || (!selectedWorker && index === 0) ? 0 : -1}
                      disabled={isSubmitting}
                      onClick={() => {
                        setSelectedId(item.id)
                        setSubmitError(null)
                      }}
                      className={cn(
                        'flex w-full flex-col gap-2 rounded-md border p-3 text-left transition-colors',
                        selected
                          ? 'border-primary bg-accent/60'
                          : 'border-input bg-card hover:bg-muted/50',
                      )}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            aria-hidden="true"
                            className={cn(
                              'flex size-4 shrink-0 items-center justify-center rounded-full border',
                              selected
                                ? 'border-primary bg-primary text-primary-foreground'
                                : 'border-muted-foreground/40',
                            )}
                          >
                            {selected ? <Check className="size-3" /> : null}
                          </span>
                          <span className="truncate font-mono text-sm font-medium text-foreground">
                            {item.id}
                          </span>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Badge
                            variant="outline"
                            className={cn(
                              item.kind === 'api' &&
                                'border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300',
                            )}
                          >
                            {formatWorkerKind(item.kind)}
                          </Badge>
                          <span className="text-xs text-muted-foreground">
                            {formatWorkerConnection(item.connection)}
                          </span>
                        </div>
                      </div>

                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 pl-6 text-xs text-muted-foreground">
                        <Badge variant="secondary" className="font-mono">
                          {item.provider || '—'}
                        </Badge>
                        <span className="break-all font-mono text-foreground">{item.models.join('、') || '—'}</span>
                        <span>{item.auth_mode === 'subscription' ? '订阅登录' : '按量密钥'}</span>
                        <span>{formatWorkerProtocol(item.protocol)}</span>
                        <span className="tabular-nums">并发 {formatCount(item.capacity)}</span>
                        {item.rpm > 0 && <span className="tabular-nums">{formatWorkerRpm(item.rpm)}</span>}
                        {item.seat && <span>席位 {item.seat}</span>}
                      </div>
                    </button>
                  )
                })}
              </div>
            )}

            <FieldError error={formError} />

            <DialogFooter>
              {pending.length === 0 ? (
                <Button variant="outline" onClick={handleClose}>
                  关闭
                </Button>
              ) : (
                <>
                  <Button variant="outline" onClick={handleClose} disabled={isSubmitting}>
                    取消
                  </Button>
                  <Button
                    onClick={handleActivateConfirm}
                    disabled={isSubmitting || !selectedWorker}
                  >
                    {isSubmitting ? '接入中…' : '确认添加'}
                  </Button>
                </>
              )}
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={handleCreateSubmit} className="space-y-3.5" noValidate>
            {!channelMode && <div className="space-y-1.5">
              <span className="text-sm font-medium">类型</span>
              <div
                role="radiogroup"
                onKeyDown={moveSelection}
                aria-label="后端类型"
                className="grid grid-cols-2 gap-2"
              >
                {(['runner', 'api'] as const).map((option) => {
                  const active = kind === option
                  return (
                    <button
                      key={option}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      tabIndex={active ? 0 : -1}
                      disabled={isSubmitting}
                      onClick={() => handleKindChange(option)}
                      className={cn(
                        'flex h-9 items-center justify-center rounded-md border text-sm font-medium transition-colors',
                        active
                          ? 'border-primary bg-accent/60 text-foreground'
                          : 'border-input bg-card text-muted-foreground hover:bg-muted/50 hover:text-foreground',
                      )}
                    >
                      {formatWorkerKind(option)}
                    </button>
                  )
                })}
              </div>
            </div>}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <label htmlFor="backend-id" className="text-sm font-medium">
                  {channelMode ? '渠道 ID' : '后端 ID'}
                </label>
                <Input
                  {...fieldErrorProps('backend-id', formError)}
                  value={backendId}
                  onChange={(event) => {
                    setBackendId(event.target.value)
                    if (submitError) setSubmitError(null)
                  }}
                  placeholder={kind === 'runner' ? `例如 ${runnerProvider}-1` : '例如 openai-1'}
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  disabled={isSubmitting || !!channel}
                  className="font-mono"
                />
                <FieldError id="backend-id" error={formError} />
              </div>

              <div className="space-y-1.5">
                <label htmlFor="backend-seat" className="text-sm font-medium">
                  席位
                </label>
                <Select
                  value={seatId}
                  onValueChange={(value) => {
                    setSeatId(value)
                    if (submitError) setSubmitError(null)
                  }}
                  disabled={isSubmitting || !!channel || seats.length === 0}
                >
                  <SelectTrigger {...fieldErrorProps('backend-seat', formError)} aria-label="席位" className="w-full font-mono">
                    <SelectValue placeholder={seats.length === 0 ? '请先新建席位' : '选择席位'} />
                  </SelectTrigger>
                  <SelectContent>
                    {seats.map((seat) => (
                      <SelectItem key={seat.id} value={seat.id} className="font-mono">
                        {seat.id}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <FieldError id="backend-seat" error={formError} />
              </div>

              {kind === 'runner' ? (
                <div className="space-y-1.5">
                  <label htmlFor="backend-model" className="text-sm font-medium">
                    公开模型
                  </label>
                  <Input
                    {...fieldErrorProps('backend-model', formError)}
                    value={model}
                    onChange={(event) => {
                      setModel(event.target.value)
                      if (submitError) setSubmitError(null)
                    }}
                    placeholder={runnerAuth === 'subscription' ? '多个模型用逗号分隔' : '模型 ID'}
                    autoComplete="off"
                    autoCorrect="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    disabled={isSubmitting}
                    className="font-mono"
                  />
                  <FieldError id="backend-model" error={formError} />
                  {runnerAuth === 'subscription' && runnerModels.length > 1 && (
                    <div className="flex max-h-28 flex-wrap gap-1.5 overflow-y-auto">
                      {runnerModels.map((name, index) => name && (
                        <button
                          key={index} type="button" disabled={isSubmitting}
                          className="inline-flex max-w-full items-center gap-1 rounded-full bg-primary/10 px-2.5 py-1 text-xs text-primary hover:bg-primary/15"
                          aria-label={`移除模型 ${name}`}
                          onClick={() => {
                            setModel(runnerModels.filter((_, i) => i !== index).join(', '))
                            setSubmitError(null)
                          }}
                        >
                          <span className="break-all font-mono">{name}</span><X className="size-3.5 shrink-0" />
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              ) : (
                <div className="space-y-1.5">
                  <label htmlFor="backend-protocol" className="text-sm font-medium">
                    协议
                  </label>
                  <Select
                    value={apiProtocol}
                    onValueChange={(value) => handleApiProtocolChange(value as ApiProtocol)}
                    disabled={isSubmitting}
                  >
                    <SelectTrigger id="backend-protocol" aria-label="协议" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {API_PROTOCOLS.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}

              <div className="space-y-1.5">
                <label htmlFor="backend-provider" className="text-sm font-medium">
                  提供方
                </label>
                {kind === 'runner' ? (
                  <Select
                    value={runnerProvider}
                    onValueChange={(value) => {
                      setRunnerProvider(value as RunnerProvider)
                      if (submitError) setSubmitError(null)
                    }}
                    disabled={isSubmitting}
                  >
                    <SelectTrigger
                      {...fieldErrorProps('backend-provider', formError)}
                      aria-label="提供方"
                      className="w-full font-mono"
                    >
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {RUNNER_PROVIDERS.map((provider) => (
                        <SelectItem key={provider} value={provider} className="font-mono">
                          {provider}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                ) : (
                  <Input
                    {...fieldErrorProps('backend-provider', formError)}
                    value={apiProvider}
                    onChange={(event) => {
                      setApiProvider(event.target.value)
                      if (submitError) setSubmitError(null)
                    }}
                    placeholder="例如 openai"
                    autoComplete="off"
                    autoCorrect="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    disabled={isSubmitting}
                    className="font-mono"
                  />
                )}
                <FieldError id="backend-provider" error={formError} />
              </div>
            </div>

            {kind === 'runner' ? (
              <>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div className="space-y-1.5">
                    <label htmlFor="backend-auth" className="text-sm font-medium">
                      认证方式
                    </label>
                    <Select
                      value={runnerAuth}
                      disabled={isSubmitting || subscriptionOnly}
                      onValueChange={(value) => {
                        setAuthChoice(value as RunnerAuthMode)
                        setSubmitError(null)
                      }}
                    >
                      <SelectTrigger id="backend-auth" aria-label="认证方式" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="subscription">订阅登录</SelectItem>
                        {!subscriptionOnly && <SelectItem value="api_key">API Key</SelectItem>}
                      </SelectContent>
                    </Select>
                  </div>

                  <div className="space-y-1.5">
                    <label htmlFor="backend-connection" className="text-sm font-medium">
                      连接方式
                    </label>
                    <Select
                      value={runnerConnection}
                      onValueChange={(value) => {
                        setRunnerConnection(value as RunnerConnection)
                        if (submitError) setSubmitError(null)
                      }}
                      disabled={isSubmitting}
                    >
                      <SelectTrigger
                        id="backend-connection"
                        aria-label="连接方式"
                        className="w-full"
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="reverse">反向连接</SelectItem>
                        <SelectItem value="http">HTTP</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </div>

                {runnerConnection === 'http' ? (
                  <div className="space-y-1.5">
                    <label htmlFor="backend-url" className="text-sm font-medium">
                      Runner 地址
                    </label>
                    <Input
                      {...fieldErrorProps('backend-url', formError)}
                      type="url"
                      value={runnerUrl}
                      onChange={(event) => {
                        setRunnerUrl(event.target.value)
                        if (submitError) setSubmitError(null)
                      }}
                      placeholder="https://runner.example.com"
                      autoComplete="off"
                      autoCorrect="off"
                      autoCapitalize="off"
                      spellCheck={false}
                      disabled={isSubmitting}
                      className="font-mono"
                    />
                    <FieldError id="backend-url" error={formError} />
                  </div>
                ) : null}
              </>
            ) : (
              <>
                <div className="space-y-1.5">
                  <label htmlFor="backend-base-url" className="text-sm font-medium">
                    Base URL
                  </label>
                  <Input
                    {...fieldErrorProps('backend-base-url', formError)}
                    type="url"
                    value={baseUrl}
                    onChange={(event) => handleBaseUrlChange(event.target.value)}
                    onBlur={() => {
                      if (kind === 'api' && secret && secretOriginRef.current === null) {
                        secretOriginRef.current = extractApiOrigin(baseUrl)
                      }
                    }}
                    placeholder={channel ? '留空保留原地址' : suggestedBaseUrl}
                    autoComplete="off"
                    autoCorrect="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    disabled={isSubmitting}
                    className="font-mono"
                  />
                  <FieldError id="backend-base-url" error={formError} />
                  <div className="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      disabled={isSubmitting}
                      onClick={() => handleBaseUrlChange(suggestedBaseUrl)}
                      className="max-w-full truncate rounded border border-border bg-muted/50 px-2 py-0.5 font-mono text-[11px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                    >
                      {suggestedBaseUrl}
                    </button>
                  </div>
                </div>

                <div className="grid grid-cols-2 gap-3">
                  <div className="space-y-1.5">
                    <label htmlFor="backend-capacity" className="text-sm font-medium">
                      并发上限
                    </label>
                    <Input
                      {...fieldErrorProps('backend-capacity', formError)}
                      type="number"
                      inputMode="numeric"
                      min={1}
                      max={65536}
                      step={1}
                      value={capacityInput}
                      onChange={(event) => {
                        setCapacityInput(event.target.value)
                        if (submitError) setSubmitError(null)
                      }}
                      placeholder="1"
                      disabled={isSubmitting}
                      className="tabular-nums"
                    />
                    <FieldError id="backend-capacity" error={formError} />
                  </div>

                  <div className="space-y-1.5">
                    <label htmlFor="backend-rpm" className="text-sm font-medium">
                      RPM
                    </label>
                    <Input
                      {...fieldErrorProps('backend-rpm', formError)}
                      type="number"
                      inputMode="numeric"
                      min={0}
                      max={10000000}
                      step={1}
                      value={rpmInput}
                      onChange={(event) => {
                        setRpmInput(event.target.value)
                        if (submitError) setSubmitError(null)
                      }}
                      placeholder="0（不限）"
                      disabled={isSubmitting}
                      className="tabular-nums"
                    />
                    <FieldError id="backend-rpm" error={formError} />
                  </div>
                </div>
              </>
            )}

            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <label htmlFor="backend-secret" className="text-sm font-medium">
                  {kind === 'runner' ? 'Runner Token' : '上游密钥'}
                </label>
                {kind === 'runner' ? (
                  <div className="flex items-center gap-1.5">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={isSubmitting}
                      onClick={handleGenerateToken}
                      className="h-7 gap-1 px-2 text-xs"
                    >
                      <RefreshCw className="size-3" />
                      生成令牌
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={isSubmitting || !secret}
                      onClick={() => copySecretValue(secret)}
                      className="h-7 gap-1 px-2 text-xs"
                    >
                      {copiedSecret ? <Check className="size-3" /> : <Copy className="size-3" />}
                      {copiedSecret ? '已复制' : '复制令牌'}
                    </Button>
                  </div>
                ) : null}
              </div>
              <div className="relative">
                <Input
                  {...fieldErrorProps('backend-secret', formError)}
                  type={showSecret ? 'text' : 'password'}
                  value={secret}
                  onChange={(event) => {
                    const nextSecret = event.target.value
                    clearCopyTimer()
                    setSecret(nextSecret)
                    setSecretGenerated(false)
                    setCopiedSecret(false)
                    secretOriginRef.current =
                      kind === 'api' && nextSecret ? extractApiOrigin(baseUrl) : null
                    if (submitError) setSubmitError(null)
                  }}
                  placeholder={kind === 'runner' ? '至少 32 位字符' : channel ? '留空保留原密钥' : '输入上游密钥'}
                  autoComplete="new-password"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  disabled={isSubmitting}
                  className="pr-9 font-mono"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  onClick={() => setShowSecret((prev) => !prev)}
                  aria-label={showSecret ? '隐藏密钥' : '显示密钥'}
                  disabled={isSubmitting}
                  className="absolute top-1/2 right-1 size-7 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                >
                  {showSecret ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                </Button>
              </div>
              <FieldError id="backend-secret" error={formError} />
            </div>

            {kind === 'api' && <ChannelModels
              models={models} disabled={isSubmitting} error={formError}
              onChange={(next) => {
                setModels(next)
                setSubmitError(null)
              }}
            />}

            <FieldError error={formError} />

            <DialogFooter>
              <Button type="button" variant="outline" onClick={handleClose} disabled={isSubmitting}>
                取消
              </Button>
              <Button type="submit" disabled={isSubmitting || seats.length === 0}>
                {isSubmitting ? '保存中…' : channel ? '保存为待验证' : channelMode ? '创建渠道' : '创建后端'}
              </Button>
            </DialogFooter>
          </form>
        )}
        </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
