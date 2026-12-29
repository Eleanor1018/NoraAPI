import type { WorkerStatus } from '@/lib/api'
import { accountIssue, isAccountStale, loginLabel, providerName } from '@/lib/runner-account'

const dateTime = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
})

function duration(minutes: number) {
  if (minutes % 1440 === 0) return minutes / 1440 + ' 天'
  if (minutes % 60 === 0) return minutes / 60 + ' 小时'
  return minutes + ' 分钟'
}

function listingLabel(listed?: boolean) {
  return listed == null ? '未知' : listed ? '已列出' : '未列出'
}

export function RunnerAccountCard({ worker }: { worker: WorkerStatus }) {
  if (worker.auth_mode !== 'subscription') return null
  const title = providerName(worker.provider) + ' 账号'
  const a = worker.account
  const issue = accountIssue(a)
  return (
    <section aria-label={title} className="rounded-2xl bg-primary/5 p-4 text-sm">
      <div className="flex items-center justify-between">
        <h3 className="font-medium">{title}</h3>
        <span className="text-xs text-muted-foreground">
          {worker.online ? '在线' : '离线'} · {loginLabel(a)}
        </span>
      </div>
      {a && (
        <>
          <div className="mt-1 text-xs text-muted-foreground">
            {dateTime.format(a.checkedAt * 1000)} 核验
            {a.restartRequired && <span className="ml-2 text-amber-700 dark:text-amber-400">重新登录后重启实例</span>}
            {!a.restartRequired && isAccountStale(worker) && <span className="ml-2 text-amber-700 dark:text-amber-400">数据已过期</span>}
          </div>
          {(a.login === 'verified' || a.login === 'unconfirmed') && (
            <>
              <dl className="mt-3 grid grid-cols-2 gap-2 text-xs">
                <dt className="text-muted-foreground">套餐</dt>
                <dd className="text-right">{a.plan ?? '未知'}</dd>
                {worker.models.length === 1 && (
                  <>
                    <dt className="text-muted-foreground">配置模型</dt>
                    <dd className="text-right">{listingLabel(a.listed)}</dd>
                  </>
                )}
                <dt className="text-muted-foreground">订阅额度</dt>
                <dd className="text-right">{issue ?? (a.allowed ? '可用' : '未知')}</dd>
              </dl>
              {[a.primary, a.secondary].map((window, i) => {
                if (!window) return null
                const label = window.minutes ? duration(window.minutes) : i ? '次窗口' : '主窗口'
                return (
                  <div key={i} className="mt-3 text-xs tabular-nums">
                    <div className="flex flex-wrap justify-between gap-1">
                      <span>
                        {label} · 已用 {window.used}%
                      </span>
                      {window.resetsAt && (
                        <span className="text-muted-foreground">
                          {dateTime.format(window.resetsAt * 1000)} 重置
                        </span>
                      )}
                    </div>
                    {window.observedAt && (
                      <div className="mt-1 text-muted-foreground">
                        {dateTime.format(window.observedAt * 1000)} 上报
                      </div>
                    )}
                    <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-primary/10">
                      <div
                        className="h-full rounded-full bg-primary"
                        style={{ width: window.used + '%' }}
                      />
                    </div>
                  </div>
                )
              })}
            </>
          )}
        </>
      )}
      {worker.models.length > 1 && (
        <ul aria-label="授权模型" className="mt-3 max-h-44 space-y-1.5 overflow-y-auto border-t border-primary/10 pt-3 text-xs">
          {worker.models.map(model => {
            const listed = a?.modelListings.get(model)
            return (
              <li key={model} className="flex items-center justify-between gap-2">
                <span className="break-all font-mono">{model}</span>
                <span className="shrink-0 rounded-full bg-background/80 px-2 py-1 text-muted-foreground">
                  {worker.provider === 'antigravity' && listed === false ? '未列出 · 停派' : listingLabel(listed)}
                </span>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
