import { RunnerModels, type ModelTrial } from '@/components/RunnerModels'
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

// Listed is the normal state, so only exceptions are labelled. Antigravity
// receives work only for models it explicitly lists, so unknown matters there.
function listingIssue(provider: string, listed?: boolean) {
  if (listed) return ''
  if (provider === 'antigravity') return listed === false ? '未列出，已停派' : '未知'
  return listed === false ? '未列出' : ''
}

const cautionText = 'text-amber-700 dark:text-amber-400'

export function RunnerAccountCard({ worker, trial }: { worker: WorkerStatus; trial?: ModelTrial }) {
  if (worker.auth_mode !== 'subscription') return null
  const title = providerName(worker.provider) + ' 账号'
  const a = worker.account
  const issue = accountIssue(a)
  const checked = a && `${dateTime.format(a.checkedAt * 1000)} 核验`
  const stale = isAccountStale(worker)
  const single = !worker.model_checks && worker.models.length === 1
    ? listingIssue(worker.provider, a?.listed ?? a?.modelListings.get(worker.models[0]))
    : ''
  return (
    <section aria-label={title} className="rounded-2xl bg-primary/5 p-4 text-sm">
      <div className="flex items-center justify-between">
        <h3 className="font-medium">{title}</h3>
        <span className="flex gap-2 text-xs text-muted-foreground" title={checked}>
          {!worker.online && <span>离线</span>}
          <span>{loginLabel(a)}</span>
        </span>
      </div>
      {a && (
        <>
          {(a.restartRequired || stale) && (
            <p className={`mt-1 text-xs ${cautionText}`}>
              {a.restartRequired ? '重新登录后重启实例' : `数据已过期，${checked}`}
            </p>
          )}
          {(a.login === 'verified' || a.login === 'unconfirmed') && (
            <>
              <dl className="mt-3 grid grid-cols-2 gap-2 text-xs">
                {a.plan && (
                  <>
                    <dt className="text-muted-foreground">套餐</dt>
                    <dd className="text-right">{a.plan}</dd>
                  </>
                )}
                {single && (
                  <>
                    <dt className="text-muted-foreground">配置模型</dt>
                    <dd className="text-right">{single}</dd>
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
                      <span className="flex gap-2">
                        <span className="text-muted-foreground">{label}</span>
                        <span>已用 {window.used}%</span>
                      </span>
                      {window.resetsAt && (
                        <span className="text-muted-foreground">
                          {dateTime.format(window.resetsAt * 1000)} 重置
                        </span>
                      )}
                    </div>
                    {window.observedAt && a.checkedAt - window.observedAt > 300 && (
                      <div className="mt-1 text-muted-foreground">
                        {dateTime.format(window.observedAt * 1000)} 上报
                      </div>
                    )}
                    <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-primary/10">
                      <div
                        className={`h-full rounded-full ${window.used >= 90 ? 'bg-destructive' : 'bg-primary'}`}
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
      {worker.model_checks ? (
        <RunnerModels key={JSON.stringify([worker.id, worker.provider, worker.seat, worker.models, worker.runner_revision])} worker={worker} trial={trial} />
      ) : worker.models.length > 1 && (
        <ul aria-label="授权模型" className="mt-3 max-h-44 space-y-1.5 overflow-y-auto border-t border-primary/10 pt-3 text-xs">
          {worker.models.map(model => {
            const label = a ? listingIssue(worker.provider, a.modelListings.get(model)) : ''
            return (
              <li key={model} className="flex items-center justify-between gap-2">
                <span className="break-all font-mono">{model}</span>
                {label && <span className={`shrink-0 ${cautionText}`}>{label}</span>}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
