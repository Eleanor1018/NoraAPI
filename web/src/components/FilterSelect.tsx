import { ArrowUpDown } from 'lucide-react'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

export function FilterSelect({
  value,
  onValueChange,
  label,
  options,
  icon,
  className,
}: {
  value: string
  onValueChange: (value: string) => void
  label: string
  options: Array<{ value: string; label: string }>
  icon?: boolean
  className?: string
}) {
  return (
    <Select value={value} onValueChange={onValueChange}>
      <SelectTrigger
        size="sm"
        aria-label={label}
        className={cn(
          'h-9 w-full min-w-0 rounded-full px-3 text-xs *:data-[slot=select-value]:mr-auto sm:w-[130px]',
          className,
        )}
      >
        {icon && <ArrowUpDown className="size-3.5 shrink-0 text-primary/70" />}
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        {options.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
