import { useRef, type KeyboardEvent } from 'react'

/** Moves focus to the page content without making it a permanent click target. */
export function focusMain() {
  const main = document.getElementById('main')
  if (!main) return
  main.tabIndex = -1
  main.addEventListener('blur', () => main.removeAttribute('tabindex'), { once: true })
  main.focus({ preventScroll: true })
}

interface Origin {
  element: Element | null
  parent?: Origin
}

const openDialogs: Origin[] = []

/**
 * Radix only restores focus to a dialog's own trigger, and most dialogs here are
 * opened from state. Remember what was focused instead. When that element is gone,
 * fall back to whatever opened the previous dialog, then to the page content.
 */
export function useFocusReturn({ onOpenAutoFocus, onCloseAutoFocus }: {
  onOpenAutoFocus?: (event: Event) => void
  onCloseAutoFocus?: (event: Event) => void
}) {
  const current = useRef<Origin | null>(null)
  return {
    onOpenAutoFocus(event: Event) {
      const origin = { element: document.activeElement, parent: openDialogs.at(-1) }
      current.current = origin
      openDialogs.push(origin)
      onOpenAutoFocus?.(event)
    },
    onCloseAutoFocus(event: Event) {
      onCloseAutoFocus?.(event)
      const origin = current.current
      current.current = null
      const index = origin ? openDialogs.indexOf(origin) : -1
      if (index >= 0) openDialogs.splice(index, 1)
      if (event.defaultPrevented) return
      event.preventDefault()
      // A dialog opened on top of this one keeps the focus.
      if (index >= 0 && index < openDialogs.length) return
      for (let at: Origin | null | undefined = origin; at; at = at.parent) {
        const { element } = at
        if (!(element instanceof HTMLElement) || element === document.body || !element.isConnected) continue
        element.focus()
        if (document.activeElement === element) return
      }
      focusMain()
    },
  }
}

const steps: Record<string, number> = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }

/** Arrow, Home and End keys for a tablist or radiogroup built from buttons. */
export function moveSelection(event: KeyboardEvent<HTMLElement>) {
  const items = [...event.currentTarget.querySelectorAll<HTMLElement>(
    '[role=tab]:not(:disabled), [role=radio]:not(:disabled)',
  )]
  const at = items.indexOf(document.activeElement as HTMLElement)
  if (at < 0) return
  let next = -1
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = items.length - 1
  else if (event.key in steps) next = (at + steps[event.key] + items.length) % items.length
  if (next < 0) return
  event.preventDefault()
  items[next].focus()
  items[next].click()
}
