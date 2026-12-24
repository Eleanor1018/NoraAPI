import { Component, type ReactNode } from 'react'
import { AlertCircle, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { cn } from '@/lib/utils'

interface LoadBoundaryProps {
  title: string
  /** Clears the error when it changes; omit to keep the error until the page is refreshed. */
  resetKey?: string
  fullPage?: boolean
  children: ReactNode
}

interface LoadBoundaryState {
  failed: boolean
}

export class LoadBoundary extends Component<LoadBoundaryProps, LoadBoundaryState> {
  state: LoadBoundaryState = { failed: false }

  static getDerivedStateFromError(): LoadBoundaryState {
    return { failed: true }
  }

  componentDidUpdate(prevProps: LoadBoundaryProps, prevState: LoadBoundaryState) {
    if (prevState.failed && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ failed: false })
    }
  }

  render() {
    const { title, fullPage, children } = this.props
    if (!this.state.failed) return children

    const card = (
      <Card
        role="alert"
        className={cn(
          'min-h-60 items-center justify-center gap-4 rounded-3xl p-6 text-center',
          fullPage && 'w-full max-w-sm',
        )}
      >
        <span className="grid size-11 place-items-center rounded-2xl bg-secondary text-primary">
          <AlertCircle className="size-5" aria-hidden />
        </span>
        <div className="space-y-1">
          <h2 className="text-[15px] font-semibold">{title}</h2>
          <p className="text-xs text-muted-foreground">刷新后需重新登录</p>
        </div>
        {/* React.lazy caches a rejected import, and a new release may have removed the old
            chunk, so only a full reload is sure to recover. */}
        <Button size="sm" onClick={() => window.location.reload()}>
          <RefreshCw className="size-3.5" />
          刷新页面
        </Button>
      </Card>
    )

    return fullPage ? <main className="grid min-h-svh place-items-center p-6">{card}</main> : card
  }
}
