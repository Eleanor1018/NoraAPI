import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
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
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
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
  type ProjectInput,
  type ProjectStatus,
} from '@/lib/api'
import { formatCount, formatExactTimestamp } from '@/lib/format'
import { cn } from '@/lib/utils'

interface KeysSectionProps {
  keys: ApiKeyStatus[]
  seats: SeatStatus[]
  projects: ProjectStatus[]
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

export function KeysSection({ keys, seats, projects, onSaveProject, onCreateKey, onRevokeKey }: KeysSectionProps) {
  const [filter, setFilter] = useState('*')
  const [projectDialog, setProjectDialog] = useState<ProjectStatus | 'new' | null>(null)
  const [projectId, setProjectId] = useState('')
  const byId = new Map(projects.map(p => [p.id, p]))
  const selected = byId.get(filter)
  const visible = filter === '*' ? keys : keys.filter(k => k.project === filter)
  const state = (item: ApiKeyStatus) => keyState(item, byId.get(item.project))
  const [createOpen, setCreateOpen] = useState(false)
  const [keyName, setKeyName] = useState('')
  const [seatId, setSeatId] = useState('')
  const [isCreating, setIsCreating] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)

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
    if (!createOpen) {
      setKeyName('')
      setSeatId('')
      setIsCreating(false)
      setCreateError(null)
      return
    }
    setSeatId((current) => {
      if (current && seats.some((s) => s.id === current)) return current
      return seats[0]?.id ?? ''
    })
  }, [createOpen, seats])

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

  const handleCreateSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (isCreating) return

    const name = keyName.trim()
    const seat = seatId.trim()
    if (!name) {
      setCreateError('请输入密钥名称')
      return
    }
    if (!seat) {
      setCreateError('请选择席位')
      return
    }

    setIsCreating(true)
    setCreateError(null)
    try {
      const created = await onCreateKey({ name, seat, project: projectId })
      setCreateOpen(false)
      setCopiedIssued(false)
      setFilter(created.project || '*')
      setIssuedKey(created)
    } catch (error) {
      if (isAbortError(error)) {
        setCreateOpen(false)
        return
      }
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          setCreateOpen(false)
          return
        }
        setCreateError(error.message)
      } else {
        setCreateError('创建密钥失败，请稍后重试。')
      }
    } finally {
      setIsCreating(false)
    }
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
    <section aria-label="密钥" className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <FilterSelect
            label="项目筛选" value={filter} onValueChange={setFilter}
            className="w-auto max-w-56 sm:w-auto"
            options={[
              { value: '*', label: '全部项目' },
              ...projects.map(p => ({ value: p.id, label: `${p.name} · ${p.seat}${p.paused ? ' · 已暂停' : ''}` })),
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
          <Button variant="outline" size="sm" onClick={() => setProjectDialog('new')}>
            <FolderPlus />新建项目
          </Button>
          <Button size="sm" disabled={selected?.paused} onClick={() => {
            setProjectId(selected?.id ?? '')
            setSeatId(selected?.seat ?? seats[0]?.id ?? '')
            setCreateOpen(true)
          }}>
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

      <div className="hidden overflow-hidden rounded-2xl border border-border/80 bg-card shadow-panel md:block">
        <Table>
          <TableHeader>
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <TableHead className="pl-3">名称</TableHead>
              <TableHead>ID</TableHead>
              <TableHead>项目 / 席位</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">创建时间</TableHead>
              <TableHead className="pr-3 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {sortedKeys.length === 0 ? (
              <TableRow>
                <TableCell colSpan={6} className="h-20 text-center text-sm text-muted-foreground">
                  暂无密钥
                </TableCell>
              </TableRow>
            ) : (
              sortedKeys.map((item) => (
                <TableRow key={item.id} className={cn(item.revoked && 'opacity-65')}>
                  <TableCell className="pl-3 font-medium text-foreground">
                    {item.name || '—'}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">
                    {item.id}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-foreground">
                    <div>{byId.get(item.project)?.name ?? '未分组'}</div>
                    {item.seat || '—'}
                  </TableCell>
                  <TableCell>
                    <KeyStateBadge state={state(item)} />
                  </TableCell>
                  <TableCell className="text-right text-xs text-muted-foreground tabular-nums">
                    {formatExactTimestamp(item.created_at || null)}
                  </TableCell>
                  <TableCell className="pr-3 text-right">
                    {item.revoked ? (
                      <span className="text-xs text-muted-foreground">—</span>
                    ) : (
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => setRevokeTarget(item)}
                        className="h-7 px-2.5 text-xs text-destructive hover:text-destructive"
                      >
                        吊销
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </div>

      <div className="space-y-2.5 md:hidden">
        {sortedKeys.length === 0 ? (
          <div className="rounded-2xl border border-border/80 bg-card py-10 text-center text-sm text-muted-foreground shadow-panel">
            暂无密钥
          </div>
        ) : (
          sortedKeys.map((item) => (
            <div
              key={item.id}
              className={cn(
                'space-y-2 rounded-2xl border border-border/80 bg-card p-3.5 shadow-tile',
                item.revoked && 'opacity-65',
              )}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 space-y-0.5">
                  <div className="truncate text-sm font-medium text-foreground">
                    {item.name || '—'}
                  </div>
                  <div className="truncate font-mono text-xs text-muted-foreground">{item.id}</div>
                </div>
                <KeyStateBadge state={state(item)} />
              </div>

              <div className="grid grid-cols-2 gap-x-3 gap-y-1 border-t border-border pt-2 text-xs">
                <div className="min-w-0">
                  <span className="text-muted-foreground">项目 / 席位</span>
                  <p className="truncate">{byId.get(item.project)?.name ?? '未分组'} · {item.seat || '—'}</p>
                </div>
                <div className="min-w-0 tabular-nums">
                  <span className="text-muted-foreground">创建时间</span>
                  <p className="truncate">{formatExactTimestamp(item.created_at || null)}</p>
                </div>
              </div>

              {!item.revoked ? (
                <div className="flex justify-end border-t border-border pt-2">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setRevokeTarget(item)}
                    className="h-8 text-xs text-destructive hover:text-destructive"
                  >
                    吊销
                  </Button>
                </div>
              ) : null}
            </div>
          ))
        )}
      </div>

      <Dialog
        open={createOpen || issuedKey !== null}
        onOpenChange={(nextOpen) => {
          if (nextOpen) return
          if (issuedKey) {
            handleCloseIssued()
            return
          }
          if (!isCreating) setCreateOpen(false)
        }}
      >
        <DialogContent
          showCloseButton={issuedKey !== null || !isCreating}
          className="max-h-[85svh] overflow-y-auto"
        >
          {issuedKey ? (
            <>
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
            </>
          ) : (
            <>
              <DialogHeader>
                <DialogTitle>新建密钥</DialogTitle>
                <DialogDescription className="sr-only">创建平台密钥</DialogDescription>
              </DialogHeader>

              <form onSubmit={handleCreateSubmit} className="space-y-4" noValidate>
                <div className="space-y-1.5">
                  <label htmlFor="key-name" className="text-sm font-medium">
                    名称
                  </label>
                  <Input
                    id="key-name"
                    value={keyName}
                    onChange={(event) => {
                      setKeyName(event.target.value)
                      if (createError) setCreateError(null)
                    }}
                    placeholder="例如 Mac"
                    maxLength={128}
                    autoComplete="off"
                    disabled={isCreating}
                  />
                </div>

                <div className="space-y-1.5">
                  <label htmlFor="key-seat" className="text-sm font-medium">
                    席位
                  </label>
                  <Select
                    value={seatId}
                    onValueChange={(value) => {
                      setSeatId(value)
                      setProjectId('')
                      if (createError) setCreateError(null)
                    }}
                    disabled={isCreating || seats.length === 0}
                  >
                    <SelectTrigger id="key-seat" aria-label="席位" className="w-full font-mono">
                      <SelectValue placeholder={seats.length === 0 ? '请先新建席位' : '选择席位'} />
                    </SelectTrigger>
                    <SelectContent>
                      {seats.map((seat) => (
                        <SelectItem key={seat.id} value={seat.id} className="font-mono">
                          {seat.id}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>

                <div className="space-y-1.5">
                  <label htmlFor="key-project" className="text-sm font-medium">项目</label>
                  <Select value={projectId || '-'} onValueChange={id => setProjectId(id === '-' ? '' : id)}>
                    <SelectTrigger id="key-project" aria-label="项目" className="w-full"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="-">未分组</SelectItem>
                      {projects.filter(p => p.seat === seatId && !p.paused).map(p =>
                        <SelectItem key={p.id} value={p.id}>{p.name}</SelectItem>,
                      )}
                    </SelectContent>
                  </Select>
                </div>
                {createError ? (
                  <p role="alert" className="text-sm text-destructive">
                    {createError}
                  </p>
                ) : null}

                <DialogFooter>
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => setCreateOpen(false)}
                    disabled={isCreating}
                  >
                    取消
                  </Button>
                  <Button
                    type="submit"
                    disabled={isCreating || !keyName.trim() || !seatId.trim()}
                  >
                    {isCreating ? '创建中…' : '创建'}
                  </Button>
                </DialogFooter>
              </form>
            </>
          )}
        </DialogContent>
      </Dialog>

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
              {revokeTarget ? `${revokeTarget.name || revokeTarget.id} · ${revokeTarget.id}` : ''}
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
