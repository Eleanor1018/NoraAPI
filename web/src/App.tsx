import { lazy, Suspense } from 'react'
import { Loader2 } from 'lucide-react'
import { SignInView } from '@/components/SignInView'
import { useGatewayConsole } from '@/hooks/useGatewayConsole'

const ConsoleShell = lazy(() => import('./ConsoleShell'))

export default function App() {
  const gateway = useGatewayConsole()
  if (!gateway.authenticated || !gateway.status) {
    return (
      <SignInView
        mode={gateway.authMode}
        isSubmitting={gateway.isSigningIn}
        error={gateway.signInError}
        sessionNotice={gateway.sessionNotice}
        onSubmit={gateway.signIn}
        onClearError={gateway.clearSignInError}
      />
    )
  }

  return (
    <Suspense fallback={
      <div role="status" aria-label="载入控制台" className="grid min-h-svh place-items-center">
        <Loader2 className="animate-spin text-primary" />
      </div>
    }>
      <ConsoleShell gateway={gateway} status={gateway.status} />
    </Suspense>
  )
}
