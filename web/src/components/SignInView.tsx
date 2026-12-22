import { useId, useState, type FormEvent } from 'react'
import {
  AlertCircle,
  ArrowRight,
  Eye,
  EyeOff,
  Info,
  KeyRound,
  Loader2,
  Lock,
  Mail,
} from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import type { AuthMode } from '@/lib/api'
import twilightArt from './twilight.svg'
import './sign-in.css'

interface SignInViewProps {
  mode: AuthMode | null
  isSubmitting: boolean
  error: string | null
  sessionNotice: string | null
  onSubmit: (account: string, password: string) => Promise<boolean>
  onClearError: () => void
}

export function SignInView({
  mode,
  isSubmitting,
  error,
  sessionNotice,
  onSubmit,
  onClearError,
}: SignInViewProps) {
  const [account, setAccount] = useState('')
  const [secret, setSecret] = useState('')
  const [visible, setVisible] = useState(false)

  const accountId = useId()
  const secretId = useId()
  const errorId = useId()

  const isAccount = mode === 'account'
  const isLoading = !mode || isSubmitting
  const secretLabel = isAccount ? '密码' : '运维令牌'
  const ready = Boolean(mode && !isSubmitting && (isAccount ? account.trim() && secret : secret.trim()))
  const SecretIcon = isAccount ? Lock : KeyRound

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!ready) return
    setVisible(false)
    if (await onSubmit(account, secret)) setSecret('')
  }

  return (
    <div className="si-page">
      <div className="si-art-panel" aria-hidden="true">
        <div className="si-art-frame">
          <img
            src={twilightArt}
            alt=""
            draggable={false}
            className="si-art-img"
          />
        </div>
      </div>

      <main className="si-main">
        <div className="si-shell">
          <header className="si-brand">
            <BrandMark size="md" className="si-brand-mark" />
            <h1 className="si-brand-name">NoraAPI</h1>
          </header>

          {sessionNotice && (
            <p role="status" aria-live="polite" className="si-notice">
              <Info className="si-notice-icon" strokeWidth={1.9} aria-hidden="true" />
              <span>{sessionNotice}</span>
            </p>
          )}

          <form
            onSubmit={handleSubmit}
            method="post"
            className="si-form"
            aria-busy={isLoading}
          >
            {!mode && (
              <div className="si-skeleton-stack" aria-hidden="true">
                <div className="si-skeleton-field" />
                <div className="si-skeleton-field" />
              </div>
            )}

            {isAccount && (
              <div
                className="si-field"
                data-invalid={Boolean(error) || undefined}
              >
                <Input
                  id={accountId}
                  name="account"
                  type="email"
                  autoComplete="username"
                  autoCapitalize="none"
                  spellCheck={false}
                  placeholder="账号"
                  aria-label="账号"
                  aria-invalid={Boolean(error) || undefined}
                  aria-describedby={error ? errorId : undefined}
                  value={account}
                  required
                  disabled={isSubmitting}
                  onChange={(event) => {
                    setAccount(event.target.value)
                    if (error) onClearError()
                  }}
                  className="si-input"
                />
                <label htmlFor={accountId} className="si-label">
                  账号
                </label>
                <Mail className="si-field-icon" strokeWidth={1.75} aria-hidden="true" />
              </div>
            )}

            {mode && (
              <div
                className="si-field"
                data-invalid={Boolean(error) || undefined}
              >
                <Input
                  id={secretId}
                  name={isAccount ? 'password' : 'operator-token'}
                  type={visible ? 'text' : 'password'}
                  autoComplete={isAccount ? 'current-password' : 'off'}
                  autoCapitalize="none"
                  spellCheck={false}
                  placeholder={secretLabel}
                  aria-label={secretLabel}
                  aria-invalid={Boolean(error) || undefined}
                  aria-describedby={error ? errorId : undefined}
                  value={secret}
                  required
                  disabled={isSubmitting}
                  onChange={(event) => {
                    setSecret(event.target.value)
                    if (error) onClearError()
                  }}
                  className="si-input si-input-secret"
                />
                <label htmlFor={secretId} className="si-label">
                  {secretLabel}
                </label>
                <SecretIcon className="si-field-icon" strokeWidth={1.75} aria-hidden="true" />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  onClick={() => setVisible((prev) => !prev)}
                  aria-label={`${visible ? '隐藏' : '显示'}${isAccount ? '密码' : '令牌'}`}
                  disabled={isSubmitting}
                  className="si-eye-btn"
                >
                  {visible ? (
                    <EyeOff className="size-[18px]" strokeWidth={1.75} aria-hidden="true" />
                  ) : (
                    <Eye className="size-[18px]" strokeWidth={1.75} aria-hidden="true" />
                  )}
                </Button>
              </div>
            )}

            {error && (
              <p id={errorId} role="alert" className="si-alert">
                <AlertCircle className="si-alert-icon" strokeWidth={1.9} aria-hidden="true" />
                <span>{error}</span>
              </p>
            )}

            <Button
              type="submit"
              disabled={!ready}
              data-loading={isLoading || undefined}
              className="si-submit"
            >
              {isLoading ? (
                <Loader2 className="size-[18px] animate-spin" aria-label="连接中" />
              ) : (
                <>
                  <span>{isAccount ? '登录' : '连接控制台'}</span>
                  <ArrowRight
                    className="size-[18px] si-submit-arrow"
                    strokeWidth={2}
                    aria-hidden="true"
                  />
                </>
              )}
            </Button>
          </form>
        </div>
      </main>
    </div>
  )
}
