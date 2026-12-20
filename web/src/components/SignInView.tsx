import { useState, type FormEvent } from 'react'
import {
  AlertCircle,
  AlertTriangle,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  ShieldCheck,
} from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'

interface SignInViewProps {
  isSubmitting: boolean
  error: string | null
  sessionNotice: string | null
  onSubmit: (token: string) => Promise<boolean>
  onClearError: () => void
}

export function SignInView({
  isSubmitting,
  error,
  sessionNotice,
  onSubmit,
  onClearError,
}: SignInViewProps) {
  const [tokenInput, setTokenInput] = useState('')
  const [showToken, setShowToken] = useState(false)

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (isSubmitting) return
    const ok = await onSubmit(tokenInput)
    if (ok) {
      setTokenInput('')
    }
  }

  return (
    <div className="nora-canvas-wash flex min-h-dvh flex-col items-center justify-center px-4 py-10 sm:px-6">
      <main className="md3-rise-in w-full max-w-[440px] space-y-5">
        <div className="flex flex-col items-center text-center">
          <div className="mb-4 rounded-[18px] bg-surface-container-lowest p-2 shadow-[0_8px_24px_rgba(23,87,120,0.12)] ring-1 ring-outline-variant/60">
            <BrandMark size="lg" />
          </div>
          <div className="flex items-center gap-2">
            <h1 className="text-2xl font-semibold tracking-tight text-on-surface">
              NoraAPI
            </h1>
            <Badge variant="default">网关控制面</Badge>
          </div>
          <p className="mt-2 text-sm text-on-surface-variant">
            常驻 CLI 实例网关与调度控制台
          </p>
        </div>

        <Card className="rounded-[28px] border-outline-variant/70 shadow-[0_12px_36px_rgba(21,28,36,0.06)]">
          <CardContent className="space-y-5 p-6 sm:p-7">
            <div className="space-y-1">
              <h2 className="text-base font-semibold text-on-surface">
                验证运维身份
              </h2>
              <p className="text-xs leading-relaxed text-on-surface-variant">
                请输入专用运维令牌以查看实时调度状态并管理实例排空。
              </p>
            </div>

            {sessionNotice ? (
              <div
                role="status"
                className="flex items-start gap-2.5 rounded-[16px] bg-warning-container/85 px-3.5 py-3 text-xs leading-relaxed text-on-warning-container"
              >
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                <span>{sessionNotice}</span>
              </div>
            ) : null}

            <form onSubmit={handleSubmit} className="space-y-4" noValidate>
              <div className="space-y-2">
                <label
                  htmlFor="operator-token"
                  className="block text-xs font-medium text-on-surface"
                >
                  运维令牌（Operator Token）
                </label>
                <div className="relative">
                  <KeyRound
                    aria-hidden="true"
                    className="pointer-events-none absolute top-1/2 left-3.5 h-4 w-4 -translate-y-1/2 text-on-surface-variant"
                  />
                  <Input
                    id="operator-token"
                    name="operator-token"
                    type={showToken ? 'text' : 'password'}
                    value={tokenInput}
                    onChange={(event) => {
                      setTokenInput(event.target.value)
                      if (error) onClearError()
                    }}
                    placeholder="输入控制面 Bearer 令牌"
                    autoComplete="off"
                    autoCorrect="off"
                    autoCapitalize="off"
                    spellCheck={false}
                    autoFocus
                    disabled={isSubmitting}
                    aria-invalid={error ? true : undefined}
                    className="h-12 rounded-[16px] bg-surface-container-low/55 pr-11 pl-10 font-mono text-sm focus-visible:bg-surface-container-lowest"
                  />
                  <button
                    type="button"
                    onClick={() => setShowToken((prev) => !prev)}
                    aria-label={showToken ? '隐藏令牌' : '显示令牌'}
                    disabled={isSubmitting}
                    className="absolute top-1/2 right-2 inline-flex h-8 w-8 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full text-on-surface-variant transition-colors hover:bg-surface-container hover:text-on-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/35"
                  >
                    {showToken ? (
                      <EyeOff className="h-4 w-4" />
                    ) : (
                      <Eye className="h-4 w-4" />
                    )}
                  </button>
                </div>
              </div>

              {error ? (
                <div
                  role="alert"
                  className="flex items-start gap-2.5 rounded-[16px] bg-error-container px-3.5 py-3 text-xs leading-relaxed text-on-error-container"
                >
                  <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
                  <span>{error}</span>
                </div>
              ) : null}

              <Button
                type="submit"
                size="lg"
                disabled={isSubmitting || tokenInput.trim().length === 0}
                className="h-11.5 w-full text-sm font-medium"
              >
                {isSubmitting ? (
                  <>
                    <Loader2 className="h-4 w-4 animate-spin" />
                    正在验证并连接控制面…
                  </>
                ) : (
                  '连接控制台'
                )}
              </Button>
            </form>

            <div className="rounded-[18px] bg-surface-container-low px-4 py-3.5">
              <div className="flex items-start gap-2.5">
                <ShieldCheck
                  aria-hidden="true"
                  className="mt-0.5 h-4 w-4 shrink-0 text-primary"
                />
                <ul className="space-y-1.5 text-xs leading-relaxed text-on-surface-variant">
                  <li>
                    仅使用专用运维令牌，切勿在此处输入平台 API Key 或上游 CLI 凭据。
                  </li>
                  <li>
                    令牌仅保存在当前页面内存中，刷新、关闭标签页或退出后自动清除。
                  </li>
                </ul>
              </div>
            </div>
          </CardContent>
        </Card>

        <p className="text-center font-mono text-[11px] text-on-surface-variant/80">
          GET /admin/api/status · Authorization: Bearer
        </p>
      </main>
    </div>
  )
}
