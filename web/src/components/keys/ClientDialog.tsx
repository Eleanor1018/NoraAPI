import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import type { ApiKeyStatus, WorkerStatus } from '@/lib/api'
import { formatWorkerProtocol } from '@/lib/format'
import { seatModels } from '@/lib/key-policy'

// The admin console can be reached over a local tunnel while clients use
// a separate public HTTPS origin. Never copy credentials, paths or queries.
function gatewayOrigin(address: string) {
  try {
    const url = new URL(address)
    const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
    if (url.protocol !== 'https:' && !(local && url.protocol === 'http:')) return null
    if (url.username || url.password || url.pathname !== '/' || url.search || url.hash) return null
    if (!/^[a-z0-9.:\[\]_-]+$/i.test(url.host)) return null
    return url.origin
  } catch {
    return null
  }
}

// Templates receive only public route metadata. No credential is interpolated.
function clientConfig(
  { protocol, model, provider }: Pick<WorkerStatus, 'protocol' | 'model' | 'provider'>, origin: string,
) {
  const base = JSON.stringify(origin + '/v1')
  const key = '"${NORA_CLIENT_KEY:?}"'
  if (protocol === 'responses' && provider === 'codex') {
    return {
      client: 'Codex CLI',
      text: 'mkdir -p -m 700 "$HOME/.local/share/noraapi/client" &&\n' + [
        'CODEX_HOME="$HOME/.local/share/noraapi/client"',
        `CODEX_API_KEY=${key}`,
        `codex exec -m '${model}' -c 'openai_base_url=${base}'`,
      ].join(' \\\n  '),
    }
  }
  if (protocol === 'anthropic') {
    return {
      client: 'Claude Code',
      text: `ANTHROPIC_BASE_URL='${origin}' ANTHROPIC_API_KEY=${key} \\\n  claude --bare --model '${model}'`,
    }
  }
  if (protocol === 'gemini') {
    return {
      client: 'Gemini CLI',
      text: [
        'GEMINI_CLI_HOME="$HOME/.local/share/noraapi/gemini-client"',
        `GOOGLE_GEMINI_BASE_URL='${origin}' GOOGLE_GENAI_API_VERSION=v1beta`,
        `GEMINI_API_KEY=${key} gemini --model '${model}'`,
      ].join(' \\\n  '),
    }
  }
  return {
    client: 'OpenAI Python SDK',
    text: [
      'import os',
      'from openai import OpenAI',
      '',
      `client = OpenAI(base_url=${base}, api_key=os.environ["NORA_CLIENT_KEY"])`,
      `model = ${JSON.stringify(model)}`,
    ].join('\n'),
  }
}

export function ClientDialog({ item, workers, onClose }: {
  item: ApiKeyStatus
  workers: WorkerStatus[]
  onClose: () => void
}) {
  const models = seatModels(workers, item.seat).filter(w => !item.models || item.models.includes(w.model))
  const [address, setAddress] = useState(window.location.origin)
  const [model, setModel] = useState(models[0]?.model ?? '')
  const [copied, setCopied] = useState('')
  const [failed, setFailed] = useState(false)
  const route = models.find(w => w.model === model)
  const origin = gatewayOrigin(address)
  const config = route && origin ? clientConfig(route, origin) : null

  async function copy() {
    if (!config) return
    try {
      await navigator.clipboard.writeText(config.text)
      setCopied(config.text)
      setFailed(false)
    } catch {
      setFailed(true)
    }
  }

  return (
    <Dialog open onOpenChange={open => { if (!open) onClose() }}>
      <DialogContent className="max-h-[90svh] grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>客户端接入</DialogTitle>
          <DialogDescription className="break-all">{item.name}</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <label htmlFor="client-origin" className="text-sm font-medium">网关地址</label>
          <Input id="client-origin" type="url" value={address} autoComplete="off" spellCheck={false}
            aria-invalid={!origin} aria-describedby={origin ? undefined : 'client-origin-error'}
            onChange={e => { setAddress(e.target.value); setFailed(false) }} />
          {!origin && (
            <p id="client-origin-error" role="alert" className="text-xs text-destructive">请输入 HTTPS 或本机回环地址，不含路径和参数。</p>
          )}
        </div>
        {!models.length ? <p className="text-sm text-muted-foreground">暂无已授权的公开模型</p> : (
          <Select value={route ? model : ''} onValueChange={id => { setModel(id); setFailed(false) }}>
            <SelectTrigger aria-label="接入模型" className="w-full">
              <SelectValue placeholder="选择模型" />
            </SelectTrigger>
            <SelectContent>
              {models.map(w => <SelectItem key={w.model} value={w.model}>{w.model}</SelectItem>)}
            </SelectContent>
          </Select>
        )}
        {route && config && (
          <>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <strong className="font-medium">{config.client}</strong>
              <Badge variant="outline">{formatWorkerProtocol(route.protocol)}</Badge>
              <Badge variant="secondary">{route.auth_mode === 'subscription' ? '订阅' : '按量计费'}</Badge>
            </div>
            <p className="text-sm text-muted-foreground">在本机将密钥存入环境变量 NORA_CLIENT_KEY。</p>
            <pre className="rounded-xl bg-muted p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap select-all">
              <code>{config.text}</code>
            </pre>
            {config.client === 'Codex CLI' && (
              <p className="text-xs text-muted-foreground">在命令末尾附上任务内容，或从标准输入读取。</p>
            )}
            {route.protocol === 'gemini' && (
              <p className="text-xs text-muted-foreground">在独立的 Gemini CLI 目录中选择 API Key 认证。</p>
            )}
            {failed && <p role="alert" className="text-sm text-destructive">请选中配置手动复制</p>}
            <DialogFooter>
              <Button onClick={copy}>
                {copied === config.text ? <><Check />已复制</> : <><Copy />复制配置</>}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
