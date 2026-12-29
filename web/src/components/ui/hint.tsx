import { useState, type ReactNode } from 'react'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

/** A tooltip that also opens by tap and keyboard, for hints that hover alone would hide. */
export function Hint({ text, className, children }: { text: string; className?: string; children: ReactNode }) {
  const [open, setOpen] = useState(false)
  return (
    <Tooltip open={open} onOpenChange={setOpen}>
      <TooltipTrigger
        type="button"
        onClick={(event) => {
          // Touch screens have no hover. Allow a tap to toggle the same hint.
          event.preventDefault()
          setOpen(!open)
        }}
        className={className}
      >
        {children}
      </TooltipTrigger>
      <TooltipContent sideOffset={6} collisionPadding={12} className="max-w-64 leading-5">
        {text}
      </TooltipContent>
    </Tooltip>
  )
}
