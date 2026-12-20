import { useState, type FormEvent } from 'react'
import {
  AlertCircle,
  AlertTriangle,
  Eye,
  EyeOff,
  Loader2,
} from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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
    <div className="flex min-h-svh items-center justify-center bg-background px-4 py-8">
      <main className="w-full max-w-sm">
        <Card>
          <CardHeader className="flex flex-row items-center justify-center gap-2.5 pb-2">
            <BrandMark size="sm" />
            <CardTitle className="text-xl font-semibold tracking-tight">
              NoraAPI
            </CardTitle>
          </CardHeader>

          <CardContent className="space-y-4">
            {sessionNotice ? (
              <div
                role="status"
                className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-300"
              >
                <AlertTriangle className="mt-0.5 size-4 shrink-0" />
                <span>{sessionNotice}</span>
              </div>
            ) : null}

            <form onSubmit={handleSubmit} className="space-y-4" noValidate>
              <div className="relative">
                <Input
                  id="operator-token"
                  name="operator-token"
                  type={showToken ? 'text' : 'password'}
                  value={tokenInput}
                  onChange={(event) => {
                    setTokenInput(event.target.value)
                    if (error) onClearError()
                  }}
                  placeholder="运维令牌"
                  aria-label="运维令牌"
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  autoFocus
                  disabled={isSubmitting}
                  aria-invalid={error ? true : undefined}
                  className="pr-9 font-mono"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  onClick={() => setShowToken((prev) => !prev)}
                  aria-label={showToken ? '隐藏令牌' : '显示令牌'}
                  disabled={isSubmitting}
                  className="absolute top-1/2 right-1 size-7 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                >
                  {showToken ? (
                    <EyeOff className="size-4" />
                  ) : (
                    <Eye className="size-4" />
                  )}
                </Button>
              </div>

              {error ? (
                <div
                  role="alert"
                  className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                >
                  <AlertCircle className="mt-0.5 size-4 shrink-0" />
                  <span>{error}</span>
                </div>
              ) : null}

              <Button
                type="submit"
                disabled={isSubmitting || tokenInput.trim().length === 0}
                className="w-full"
              >
                {isSubmitting ? (
                  <>
                    <Loader2 className="size-4 animate-spin" />
                    连接中…
                  </>
                ) : (
                  '连接控制台'
                )}
              </Button>
            </form>
          </CardContent>
        </Card>
      </main>
    </div>
  )
}
