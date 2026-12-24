import { Component, type ReactNode } from 'react'
import { AlertCircle, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'

interface DashboardBoundaryProps {
  resetKey: string
  children: ReactNode
}

interface DashboardBoundaryState {
  failed: boolean
}

export class DashboardBoundary extends Component<DashboardBoundaryProps, DashboardBoundaryState> {
  state: DashboardBoundaryState = { failed: false }

  static getDerivedStateFromError(): DashboardBoundaryState {
    return { failed: true }
  }

  componentDidUpdate(prevProps: DashboardBoundaryProps, prevState: DashboardBoundaryState) {
    if (prevState.failed && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ failed: false })
    }
  }

  render() {
    if (!this.state.failed) return this.props.children

    return (
      <Card
        role="alert"
        className="min-h-60 items-center justify-center gap-4 rounded-3xl p-6 text-center"
      >
        <span className="grid size-11 place-items-center rounded-2xl bg-secondary text-primary">
          <AlertCircle className="size-5" aria-hidden />
        </span>
        <div className="space-y-1">
          <h2 className="text-[15px] font-semibold">看板加载失败</h2>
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
  }
}
