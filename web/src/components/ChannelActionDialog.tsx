import { useState } from 'react'
import { Button } from '@/components/ui/button'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { ApiError, isAbortError } from '@/lib/api'
import type { Channel, ChannelAction, ChatLimitField } from '@/lib/channels'
import { formatWorkerProtocol } from '@/lib/format'

export interface ActionTarget {
  channel: Channel
  action: ChannelAction['action']
}

interface Props extends ActionTarget {
  onChange: (input: ChannelAction) => Promise<Channel>
  onClose: () => void
}

const labels = { test: '试调用', enable: '启用渠道', disable: '下线渠道' }

export function ChannelActionDialog({ channel, action, onChange, onClose }: Props) {
  const [model, setModel] = useState('')
  const [limitField, setLimitField] = useState<ChatLimitField>('max_completion_tokens')
  const chat = channel.protocol === 'chat_completions'
  const [confirmed, setConfirmed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const { id, version, check } = channel
  const mapping = channel.models.find((item) => item.model === (action === 'test' ? model : check?.model))

  async function submit() {
    if (busy || (action === 'test' && (!confirmed || !mapping))) return
    setBusy(true)
    setError('')
    try {
      await onChange(action === 'test'
        ? { id, version, action, model, confirm_usage: true, token_limit_field: chat ? limitField : undefined }
        : { id, version, action })
      onClose()
    } catch (cause) {
      if (isAbortError(cause)) return
      if (cause instanceof ApiError && cause.status === 409) {
        const detail = action === 'enable' && cause.serverMessage
        setError(detail && detail !== 'Conflict' ? detail : '渠道已变更，请刷新后重试')
      } else if (cause instanceof ApiError && cause.status === 429) setError('渠道已达并发或速率上限，请稍后重试')
      else setError(cause instanceof ApiError ? cause.message : '操作失败，请稍后重试')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent className="max-h-[85svh] grid-cols-1 overflow-auto rounded-3xl" showCloseButton={!busy}>
        <DialogHeader>
          <DialogTitle>{labels[action]}</DialogTitle>
          <DialogDescription className="break-all">
            {id} · {channel.provider} · {formatWorkerProtocol(channel.protocol)} · 按量 API
          </DialogDescription>
        </DialogHeader>
        {action === 'test' && (
          <Select value={model} onValueChange={(value) => { setModel(value); setConfirmed(false) }} disabled={busy}>
            <SelectTrigger className="w-full min-w-0" aria-label="试调用模型">
              <SelectValue placeholder="选择公开模型" />
            </SelectTrigger>
            <SelectContent className="max-w-[calc(100vw-5rem)]">
              {channel.models.map((item) => (
                <SelectItem key={item.model} value={item.model} className="break-all">{item.model}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        {action === 'test' && chat && (
          <div className="space-y-1.5">
            <label htmlFor="trial-limit" className="text-sm font-medium">输出上限参数</label>
            <Select value={limitField} disabled={busy} onValueChange={(value) => {
              setLimitField(value as ChatLimitField)
              setConfirmed(false)
            }}>
              <SelectTrigger id="trial-limit" className="w-full min-w-0">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="max_completion_tokens">max_completion_tokens</SelectItem>
                <SelectItem value="max_tokens">max_tokens</SelectItem>
              </SelectContent>
            </Select>
          </div>
        )}
        {mapping && action !== 'disable' && (
          <div className="space-y-1 rounded-2xl bg-muted/60 p-3 text-sm">
            <p className="text-xs text-muted-foreground">{action === 'test' ? '上游模型' : '试调用通过'}</p>
            <p className="break-all font-mono">
              {action === 'enable' && `${mapping.model} → `}{mapping.upstream_model || mapping.model}
            </p>
          </div>
        )}
        {action === 'test' ? (
          <label className="flex items-start gap-2.5 text-sm">
            <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-primary"
              checked={confirmed} disabled={busy || !mapping} onChange={(event) => setConfirmed(event.target.checked)} />
            我确认发起一次试调用，可能产生按量费用。
          </label>
        ) : (
          <p className="text-sm">
            {action === 'enable'
              ? `启用后，全部 ${channel.models.length} 个公开模型将开始接收请求。`
              : '下线后停止接收新请求，在途请求继续完成。'}
          </p>
        )}
        {error && <p role="alert" className="break-all text-sm text-destructive">{error}</p>}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>取消</Button>
          <Button variant={action === 'disable' ? 'destructive' : 'default'} onClick={submit}
            disabled={busy || (action === 'test' && (!confirmed || !mapping))}>
            {busy ? '处理中…' : action === 'test' ? '发起试调用' : action === 'enable' ? '确认启用' : '确认下线'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
