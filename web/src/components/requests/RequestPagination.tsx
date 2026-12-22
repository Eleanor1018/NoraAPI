import { ChevronLeft, ChevronRight } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { formatCount } from '@/lib/format'

interface RequestPaginationProps {
  page: number
  pageCount: number
  pageSize: number
  onPageChange: (page: number) => void
  onPageSizeChange: (pageSize: number) => void
}

const PAGE_SIZES = [25, 50, 100]

export function RequestPagination({
  page,
  pageCount,
  pageSize,
  onPageChange,
  onPageSizeChange,
}: RequestPaginationProps) {
  return (
    <nav aria-label="日志分页" className="flex items-center justify-between gap-2">
      <Select value={String(pageSize)} onValueChange={(value) => onPageSizeChange(Number(value))}>
        <SelectTrigger size="sm" aria-label="每页条数" className="w-[112px] text-xs">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {PAGE_SIZES.map((size) => (
            <SelectItem key={size} value={String(size)}>
              {size} 条/页
            </SelectItem>
          ))}
        </SelectContent>
      </Select>

      <div className="flex items-center gap-2">
        <span className="text-xs text-muted-foreground tabular-nums">
          {formatCount(page + 1)} / {formatCount(pageCount)} 页
        </span>
        <Button
          variant="outline"
          size="icon"
          aria-label="上一页"
          disabled={page <= 0}
          onClick={() => onPageChange(page - 1)}
          className="size-8"
        >
          <ChevronLeft />
        </Button>
        <Button
          variant="outline"
          size="icon"
          aria-label="下一页"
          disabled={page + 1 >= pageCount}
          onClick={() => onPageChange(page + 1)}
          className="size-8"
        >
          <ChevronRight />
        </Button>
      </div>
    </nav>
  )
}
