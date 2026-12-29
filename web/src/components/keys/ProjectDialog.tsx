import { useEffect, useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import { FieldError, fieldErrorProps, focusField, type FormError } from '@/components/ui/field-error'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { ApiError, type ProjectInput, type ProjectStatus, type SeatStatus } from '@/lib/api'

export function SeatPicker({ seats, value, onChange }: {
  seats: SeatStatus[]
  value: string
  onChange: (seat: string) => void
}) {
  return (
    <div className="min-w-0 space-y-1.5">
      <label htmlFor="access-seat" className="text-sm font-medium">席位</label>
      <Select value={value} onValueChange={onChange} disabled={!seats.length}>
        <SelectTrigger id="access-seat" aria-label="席位" className="w-full">
          <SelectValue placeholder="请先新建席位" />
        </SelectTrigger>
        <SelectContent>
          {seats.map(s => <SelectItem key={s.id} value={s.id}>{s.id}</SelectItem>)}
        </SelectContent>
      </Select>
    </div>
  )
}

export function ProjectDialog({ project, seats, onSave, onClose }: {
  project?: ProjectStatus
  seats: SeatStatus[]
  onSave: (input: ProjectInput) => Promise<void>
  onClose: () => void
}) {
  const [name, setName] = useState(project?.name ?? '')
  const [seat, setSeat] = useState(project?.seat ?? seats[0]?.id ?? '')
  const [paused, setPaused] = useState(project?.paused ?? false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<FormError | null>(null)
  // The server reports this one, so wait until the fields are enabled again.
  useEffect(() => {
    if (error?.field && !saving) focusField(error.field)
  }, [error, saving])

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (saving || !name.trim() || !seat) return
    setSaving(true)
    try {
      await onSave(project
        ? { id: project.id, name: name.trim(), paused: paused === project.paused ? undefined : paused }
        : { name: name.trim(), seat })
      onClose()
    } catch (err) {
      setError(err instanceof ApiError && err.status === 409
        ? { field: 'project-name', message: '该席位已有同名项目' }
        : { message: '保存失败，请刷新后重试' })
      setSaving(false)
    }
  }
  return (
    <Dialog open onOpenChange={open => { if (!open && !saving) onClose() }}>
      <DialogContent showCloseButton={!saving}>
        <DialogHeader>
          <DialogTitle>{project ? '编辑项目' : '新建项目'}</DialogTitle>
          <DialogDescription className={project ? 'break-all' : 'sr-only'}>
            {project ? `席位 ${seat}` : '选择席位并填写项目名称'}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="space-y-4">
          <fieldset disabled={saving} className="min-w-0 space-y-4">
            <div className="space-y-1.5">
              <label htmlFor="project-name" className="text-sm font-medium">项目名称</label>
              <Input {...fieldErrorProps('project-name', error)} value={name} maxLength={80} autoComplete="off"
                onChange={e => { setName(e.target.value); setError(null) }} />
              <FieldError id="project-name" error={error} />
            </div>
            {project ? (
              <label className="flex items-start gap-3 rounded-xl bg-muted/60 p-3 text-sm">
                <input type="checkbox" className="mt-1 accent-primary" checked={paused}
                  onChange={e => setPaused(e.target.checked)} />
                <span>暂停项目
                  <span className="mt-1 block text-xs text-muted-foreground">暂停期间，项目下所有密钥均无法发起新请求。</span>
                </span>
              </label>
            ) : <SeatPicker seats={seats} value={seat} onChange={setSeat} />}
          </fieldset>
          <FieldError error={error} />
          <DialogFooter>
            <Button type="button" variant="outline" disabled={saving} onClick={onClose}>取消</Button>
            <Button type="submit" disabled={saving || !seat || !name.trim()}>{project ? '保存' : '创建'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
