import { useEffect, useMemo, useRef, useState } from 'react'
import { AlertTriangle, Check, Copy, FolderPlus, Plus, Settings2 } from 'lucide-react'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { FilterSelect } from '@/components/FilterSelect'
import { ClientDialog } from '@/components/keys/ClientDialog'
import { KeyDialog } from '@/components/keys/KeyDialog'
import { ProjectDialog } from '@/components/keys/ProjectDialog'
import { keyState } from '@/lib/key-policy'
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  ApiError,
  isAbortError,
  type ApiKeyStatus,
  type CreateKeyInput,
  type IssuedApiKey,
  type SeatStatus,
  type KeyPolicyInput,
  type WorkerStatus,
  type ProjectInput,
  type ProjectStatus,
} from '@/lib/api'
import { formatCount, formatExactTimestamp } from '@/lib/format'
import { cn } from '@/lib/utils'

interface KeysSectionProps {
  keys: ApiKeyStatus[]
  seats: SeatStatus[]
  projects: ProjectStatus[]
  workers: WorkerStatus[]
  onUpdateKey: (id: string, input: KeyPolicyInput) => Promise<void>
  onSaveProject: (input: ProjectInput) => Promise<string>
  onCreateKey: (input: CreateKeyInput) => Promise<IssuedApiKey>
  onRevokeKey: (key: ApiKeyStatus) => Promise<void>
}

const compareNatural = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' }).compare

function parseTimestamp(iso: string): number {
  const ts = iso ? Date.parse(iso) : Number.NEGATIVE_INFINITY
  return Number.isNaN(ts) ? Number.NEGATIVE_INFINITY : ts
}

function KeyStateBadge({ state }: { state: string }) {
  if (state !== '有效') {
    return (
      <Badge variant="secondary" className="text-muted-foreground">
        {state}
      </Badge>
    )
  }
  return (
    <Badge variant="outline" className="gap-1.5">
      <span className="size-1.5 rounded-full bg-emerald-500" />
      有效
    </Badge>
  )
}

export function KeysSection({
  keys, seats, projects, workers, onSaveProject, onCreateKey, onUpdateKey, onRevokeKey,
}: KeysSectionProps) {
  const [filter, setFilter] = useState('*')
  const [projectDialog, setProjectDialog] = useState<ProjectStatus | 'new' | null>(null)
  const [clientId, setClientId] = useState('')
  const [editor, setEditor] = useState<ApiKeyStatus | 'new' | null>(null)
  const byId = new Map(projects.map(p => [p.id, p]))
  const selected = byId.get(filter)
  const visible = filter === '*' ? keys : keys.filter(k => k.project === filter)
  const state = (item: ApiKeyStatus) => keyState(item, byId.get(item.project))
  const client = keys.find(k => k.id === clientId && state(k) === '有效')
  const [issuedKey, setIssuedKey] = useState<IssuedApiKey | null>(null)
  const [copiedIssued, setCopiedIssued] = useState(false)
  const copyTimerRef = useRef<number | null>(null)

  const [revokeTarget, setRevokeTarget] = useState<ApiKeyStatus | null>(null)
  const [isRevoking, setIsRevoking] = useState(false)
  const [revokeError, setRevokeError] = useState<string | null>(null)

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
    setIsRevoking(false)
    setRevokeError(null)
  }, [revokeTarget])

  const sortedKeys = useMemo(
    () =>
      [...visible].sort((a, b) => {
        if (a.revoked !== b.revoked) return a.revoked ? 1 : -1
        const timeDiff = parseTimestamp(b.created_at) - parseTimestamp(a.created_at)
        if (timeDiff !== 0) return timeDiff
        return compareNatural(a.id, b.id)
      }),
    [visible],
  )

  const activeCount = visible.filter(k => state(k) === '有效').length

  const handleCloseIssued = () => {
    clearCopyTimer()
    setCopiedIssued(false)
    setIssuedKey(null)
  }

  const handleCopyIssued = () => {
    if (!issuedKey || !navigator.clipboard) return
    void navigator.clipboard.writeText(issuedKey.key).then(
      () => {
        clearCopyTimer()
        setCopiedIssued(true)
        copyTimerRef.current = window.setTimeout(() => {
          setCopiedIssued(false)
          copyTimerRef.current = null
        }, 2000)
      },
      () => setCopiedIssued(false),
    )
  }

  const handleConfirmRevoke = async () => {
    if (!revokeTarget || isRevoking) return

    setIsRevoking(true)
    setRevokeError(null)
    try {
      await onRevokeKey(revokeTarget)
      setRevokeTarget(null)
    } catch (error) {
      if (isAbortError(error)) {
        setRevokeTarget(null)
        return
      }
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          setRevokeTarget(null)
          return
        }
        setRevokeError(error.message)
      } else {
        setRevokeError('吊销密钥失败，请稍后重试。')
      }
    } finally {
      setIsRevoking(false)
    }
  }

  return (
    <section aria-label="密钥" className="space-y-3.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <FilterSelect
            label="项目筛选" value={filter} onValueChange={setFilter}
            className="w-auto max-w-56 sm:w-auto"
            options={[
              { value: '*', label: '全部项目' },
              ...projects.map(p => ({ value: p.id, label: `${p.name}（${p.seat}${p.paused ? '，已暂停' : ''}）` })),
            ]}
          />
          {selected && (
            <Button size="sm" variant="ghost" onClick={() => setProjectDialog(selected)}>
              <Settings2 />编辑项目
            </Button>
          )}
          <span className="text-xs text-muted-foreground tabular-nums">
            有效 {formatCount(activeCount)} / {formatCount(visible.length)}
          </span>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" className="h-9 px-4 text-xs" onClick={() => setProjectDialog('new')}>
            <FolderPlus />新建项目
          </Button>
          <Button size="sm" className="h-9 px-4 text-xs" disabled={selected?.paused} onClick={() => setEditor('new')}>
            <Plus />新建密钥
          </Button>
        </div>
      </div>
      {projectDialog && (
        <ProjectDialog
          project={projectDialog === 'new' ? undefined : projectDialog}
          seats={seats}
          onSave={async input => setFilter(await onSaveProject(input))}
          onClose={() => setProjectDialog(null)}
        />
      )}

      <div className="overflow-hidden rounded-2xl border border-border/80 bg-card shadow-panel">
        <Table className="block @5xl/content:table">
          <TableHeader className="hidden @5xl/content:table-header-group">
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <TableHead>密钥</TableHead>
              <TableHead>项目 / 席位</TableHead>
              <TableHead>模型权限</TableHead>
              <TableHead>并发 / RPM</TableHead>
              <TableHead>状态 / 到期</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody className="block @5xl/content:table-row-group">
            {!sortedKeys.length && (
              <TableRow className="block @5xl/content:table-row">
                <TableCell colSpan={6} className="block py-10 text-center text-muted-foreground @5xl/content:table-cell">
                  暂无密钥
                </TableCell>
              </TableRow>
            )}
            {sortedKeys.map(item => {
              const label = state(item)
              const project = byId.get(item.project)
              const scope = item.models?.join('、') ?? '跟随席位'
              return (
                <TableRow key={item.id} className={cn(
                  'grid grid-cols-2 gap-x-3 gap-y-2 p-3.5 @3xl/content:grid-cols-5 @5xl/content:table-row @max-5xl/content:[&>td]:p-0',
                  item.revoked && 'bg-muted/40 text-muted-foreground',
                )}>
                  <TableCell className="col-span-2 min-w-0 @3xl/content:col-span-1 @5xl/content:max-w-44">
                    <div className="truncate font-medium" title={item.name}>{item.name}</div>
                    <div className="mt-1 font-mono text-xs text-muted-foreground" title={formatExactTimestamp(item.created_at)}>
                      {item.id}
                    </div>
                  </TableCell>
                  <TableCell className="min-w-0 @5xl/content:max-w-36">
                    <div className="truncate" title={project?.name}>{project?.name ?? '未分组'}</div>
                    <div className="mt-1 truncate text-xs text-muted-foreground" title={item.seat}>{item.seat}</div>
                  </TableCell>
                  <TableCell className="min-w-0 @5xl/content:max-w-36">
                    <div className="text-xs text-muted-foreground @5xl/content:hidden">模型权限</div>
                    <div className="truncate @max-5xl/content:mt-1" title={scope}>{scope}</div>
                  </TableCell>
                  <TableCell className="text-xs tabular-nums">
                    <div className="text-muted-foreground @5xl/content:hidden">并发 / RPM</div>
                    <div className="@max-5xl/content:mt-1">
                      {formatCount(item.active)} / {item.max_concurrency ? formatCount(item.max_concurrency) : '不限'}
                    </div>
                    {item.rpm > 0 && (
                      <div className="mt-1 text-muted-foreground">{formatCount(item.rpm)} RPM</div>
                    )}
                  </TableCell>
                  <TableCell>
                    <KeyStateBadge state={label} />
                    {item.expires_at && !item.revoked && (
                      <div className="mt-1 text-xs text-muted-foreground tabular-nums">
                        {formatExactTimestamp(item.expires_at)}
                      </div>
                    )}
                  </TableCell>
                  <TableCell className="col-span-2 text-right @3xl/content:col-span-5 @5xl/content:col-span-1">
                    <div className="flex justify-end gap-1">
                      {label === '有效' && (
                        <Button size="sm" variant="secondary" className="px-2.5 text-xs" aria-label={`客户端接入 ${item.name || item.id}`} onClick={() => setClientId(item.id)}>
                          客户端接入
                        </Button>
                      )}
                      {!item.revoked && label !== '已过期' && (
                        <Button variant="ghost" size="sm" className="px-2 text-xs" aria-label={`编辑权限 ${item.name || item.id}`} onClick={() => setEditor(item)}>
                          编辑权限
                        </Button>
                      )}
                      {!item.revoked && (
                        <Button variant="ghost" size="sm" aria-label={`吊销 ${item.name || item.id}`} onClick={() => setRevokeTarget(item)}
                          className="px-2 text-xs text-destructive hover:text-destructive">吊销</Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>

      {client && <ClientDialog item={client} workers={workers} onClose={() => setClientId('')} />}

      {editor && (
        <KeyDialog
          existing={editor === 'new' ? undefined : editor}
          initialProject={selected}
          seats={seats}
          projects={projects}
          workers={workers}
          onCreate={async input => {
            const created = await onCreateKey(input)
            setFilter(created.project || '*')
            setIssuedKey(created)
          }}
          onUpdate={onUpdateKey}
          onClose={() => setEditor(null)}
        />
      )}

      {issuedKey && (
        <Dialog open onOpenChange={open => { if (!open) handleCloseIssued() }}>
          <DialogContent className="max-h-[85svh] grid-cols-1 overflow-y-auto">
            <DialogHeader>
              <DialogTitle>密钥已创建</DialogTitle>
              <DialogDescription className="sr-only">新创建的密钥内容</DialogDescription>
            </DialogHeader>

            <div className="space-y-3">
              <div className="flex items-center gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-300">
                <AlertTriangle className="size-4 shrink-0" />
                <span>仅显示一次，关闭后无法再次查看</span>
              </div>

              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                <span>
                  名称 <strong className="font-medium text-foreground">{issuedKey.name}</strong>
                </span>
                <span>
                  席位{' '}
                  <strong className="font-mono font-medium text-foreground">
                    {issuedKey.seat}
                  </strong>
                </span>
              </div>

              <div className="flex items-center gap-2 rounded-md border border-border bg-muted/50 p-2.5">
                <code className="min-w-0 flex-1 break-all select-all font-mono text-xs text-foreground">
                  {issuedKey.key}
                </code>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={handleCopyIssued}
                  className="h-8 shrink-0 gap-1.5 px-2.5 text-xs"
                >
                  {copiedIssued ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                  {copiedIssued ? '已复制' : '复制'}
                </Button>
              </div>
            </div>

            <DialogFooter>
              <Button type="button" onClick={handleCloseIssued}>
                完成
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}

      <AlertDialog
        open={revokeTarget !== null}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && !isRevoking) setRevokeTarget(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>吊销密钥</AlertDialogTitle>
            <AlertDialogDescription className="break-all">
              <span className="font-medium text-foreground">{revokeTarget?.name || revokeTarget?.id}</span>{' '}
              将立即失效，且无法恢复。
            </AlertDialogDescription>
          </AlertDialogHeader>

          {revokeError ? (
            <p role="alert" className="text-sm text-destructive">
              {revokeError}
            </p>
          ) : null}

          <AlertDialogFooter>
            <AlertDialogCancel disabled={isRevoking}>取消</AlertDialogCancel>
            <Button variant="destructive" onClick={handleConfirmRevoke} disabled={isRevoking}>
              {isRevoking ? '吊销中…' : '确认吊销'}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}
