import { DayPicker } from 'react-day-picker'
import { zhCN } from 'react-day-picker/locale'

const navButton = 'grid size-9 place-items-center rounded-full hover:bg-muted aria-disabled:opacity-40'
const endpoint = '[&>button]:bg-primary [&>button:hover]:bg-primary [&>button]:text-primary-foreground [&>button]:font-medium'

interface RangeCalendarProps {
  month: Date
  onMonthChange: (month: Date) => void
  from?: Date
  to?: Date
  onPick: (day: Date) => void
}

export default function RangeCalendar({ month, onMonthChange, from, to, onPick }: RangeCalendarProps) {
  const first = from ?? to
  const last = to ?? from
  const singleDay = first?.toDateString() === last?.toDateString()
  return (
    <DayPicker
      mode="range"
      locale={zhCN}
      weekStartsOn={1}
      month={month}
      onMonthChange={onMonthChange}
      selected={first ? { from: first, to: last } : undefined}
      onSelect={(_, day) => onPick(day)}
      fixedWeeks
      captionLayout="dropdown"
      navLayout="after"
      startMonth={new Date(1900, 0)}
      endMonth={new Date(2100, 11)}
      formatters={{
        formatYearDropdown: (date) => date.getFullYear() + '年',
        formatMonthDropdown: (date) => date.getMonth() + 1 + '月',
      }}
      classNames={{
        root: 'w-full text-sm tabular-nums',
        month: 'relative',
        month_caption: 'flex h-10 items-center',
        dropdowns: 'flex items-center',
        dropdown_root: 'relative rounded-full hover:bg-muted focus-within:ring-2 focus-within:ring-ring',
        dropdown: 'absolute inset-0 size-full cursor-pointer opacity-0',
        caption_label: 'flex h-9 items-center gap-1 px-2 font-medium',
        chevron: 'size-4 fill-current',
        nav: 'absolute end-0 top-0.5 flex gap-1',
        button_previous: navButton,
        button_next: navButton,
        month_grid: 'w-full table-fixed border-separate border-spacing-x-0 border-spacing-y-0.5',
        weekday: 'h-8 text-xs font-medium text-muted-foreground',
        day: 'h-9 p-0 text-center',
        hidden: 'invisible',
        day_button: 'mx-auto grid size-9 place-items-center rounded-full hover:bg-primary/10 focus-visible:outline-2 focus-visible:outline-ring',
        today: '[&>button]:ring-1 [&>button]:ring-inset [&>button]:ring-primary text-primary',
        range_start: singleDay ? endpoint : endpoint + ' bg-linear-to-r from-transparent from-50% to-secondary to-50%',
        range_end: singleDay ? endpoint : endpoint + ' bg-linear-to-l from-transparent from-50% to-secondary to-50%',
        range_middle: 'bg-secondary text-secondary-foreground',
      }}
    />
  )
}
