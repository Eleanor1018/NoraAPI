import { Plus, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { FieldError, fieldErrorProps, type FormError } from '@/components/ui/field-error'
import { Input } from '@/components/ui/input'
import type { ModelMapping } from '@/lib/channels'

interface Props {
  models: ModelMapping[]
  onChange: (models: ModelMapping[]) => void
  disabled: boolean
  error: FormError | null
}

export function mappingFieldId(part: 'model' | 'upstream-model', index: number) {
  return `backend-${part}${index ? `-${index + 1}` : ''}`
}

export function ChannelModels({ models, onChange, disabled, error }: Props) {
  function update(index: number, patch: Partial<ModelMapping>) {
    onChange(models.map((item, i) => i === index ? { ...item, ...patch } : item))
  }

  return (
    <fieldset aria-label="模型映射" className="min-w-0 space-y-2" disabled={disabled}>
      <div className="flex items-center justify-between">
        <span className="text-sm font-medium">模型映射</span>
        <Button type="button" variant="ghost" size="sm" className="h-7 px-2 text-xs text-primary"
          onClick={() => onChange([...models, { model: '' }])}>
          <Plus className="size-3.5" />添加模型
        </Button>
      </div>
      <div className="space-y-2 rounded-2xl bg-muted/50 p-3">
        <div className="grid grid-cols-2 gap-2 pr-9 text-xs text-muted-foreground" aria-hidden="true">
          <span>公开模型</span>
          <span>上游模型</span>
        </div>
        {models.map((item, index) => {
          const suffix = index ? ` ${index + 1}` : ''
          return (
            <div key={index} className="grid grid-cols-[1fr_1fr_auto] items-center gap-2">
              <Input
                {...fieldErrorProps(mappingFieldId('model', index), error)}
                aria-label={`公开模型${suffix}`}
                value={item.model}
                placeholder="模型名"
                onChange={(event) => update(index, { model: event.target.value })}
                autoCapitalize="off" autoComplete="off" spellCheck={false}
              />
              <Input
                {...fieldErrorProps(mappingFieldId('upstream-model', index), error)}
                aria-label={`上游模型${suffix}`}
                value={item.upstream_model ?? ''}
                placeholder="默认同名"
                onChange={(event) => update(index, { upstream_model: event.target.value })}
                autoCapitalize="off" autoComplete="off" spellCheck={false}
              />
              <Button type="button" size="icon" variant="ghost" className="size-7 text-muted-foreground"
                aria-label={`移除模型 ${index + 1}`} disabled={models.length === 1}
                onClick={() => onChange(models.filter((_, i) => i !== index))}>
                <X className="size-4" />
              </Button>
              <div className="col-span-full empty:hidden">
                <FieldError id={mappingFieldId('model', index)} error={error} />
                <FieldError id={mappingFieldId('upstream-model', index)} error={error} />
              </div>
            </div>
          )
        })}
      </div>
    </fieldset>
  )
}
