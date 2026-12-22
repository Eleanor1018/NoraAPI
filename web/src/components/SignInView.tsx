import { useState, type FormEvent } from 'react'
import { AlertCircle, Eye, EyeOff, Loader2 } from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import type { AuthMode } from '@/lib/api'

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
  const isAccount = mode === 'account'
  const secretLabel = isAccount ? '密码' : '运维令牌'
  const ready = mode && !isSubmitting && (isAccount ? account.trim() && secret : secret.trim())

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!ready) return
    setVisible(false)
    if (await onSubmit(account, secret)) setSecret('')
  }

  return (
    <div className="flex min-h-svh items-center justify-center bg-background px-4 py-8">
      <main className="w-full max-w-sm">
        <Card>
          <CardHeader className="flex flex-row items-center justify-center gap-2.5 pb-2">
            <BrandMark size="sm" />
            <CardTitle className="text-xl font-semibold tracking-tight">NoraAPI</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {sessionNotice && <p role="status">{sessionNotice}</p>}
            <form onSubmit={handleSubmit} method="post" className="space-y-4" aria-busy={!mode || isSubmitting}>
              {isAccount && (
                <Input
                  name="account"
                  type="email"
                  autoComplete="username"
                  autoCapitalize="none"
                  spellCheck={false}
                  placeholder="账号"
                  aria-label="账号"
                  value={account}
                  required
                  disabled={isSubmitting}
                  onChange={(event) => {
                    setAccount(event.target.value)
                    if (error) onClearError()
                  }}
                />
              )}
              {mode && (
                <div className="relative">
                  <Input
                    name={isAccount ? 'password' : 'operator-token'}
                    type={visible ? 'text' : 'password'}
                    autoComplete={isAccount ? 'current-password' : 'off'}
                    autoCapitalize="none"
                    spellCheck={false}
                    placeholder={secretLabel}
                    aria-label={secretLabel}
                    value={secret}
                    required
                    disabled={isSubmitting}
                    onChange={(event) => {
                      setSecret(event.target.value)
                      if (error) onClearError()
                    }}
                    className="pr-10"
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    onClick={() => setVisible((prev) => !prev)}
                    aria-label={`${visible ? '隐藏' : '显示'}${isAccount ? '密码' : '令牌'}`}
                    disabled={isSubmitting}
                    className="absolute top-1/2 right-1 size-7 -translate-y-1/2 text-muted-foreground"
                  >
                    {visible ? <EyeOff /> : <Eye />}
                  </Button>
                </div>
              )}
              {error && (
                <p role="alert" className="flex items-center gap-2 text-sm text-destructive">
                  <AlertCircle className="size-4" />{error}
                </p>
              )}
              <Button type="submit" disabled={!ready} className="w-full">
                {isSubmitting || !mode ? <Loader2 className="animate-spin" aria-label="连接中" /> : isAccount ? '登录' : '连接控制台'}
              </Button>
            </form>
          </CardContent>
        </Card>
      </main>
    </div>
  )
}
