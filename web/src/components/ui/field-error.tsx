export interface FormError {
  message: string
  /** The id of the input at fault. Errors without one belong to the whole form. */
  field?: string
}

/** Links an input to the message that FieldError renders for it. */
export function fieldErrorProps(id: string, error: FormError | null) {
  return error?.field === id
    ? { id, 'aria-invalid': true, 'aria-describedby': id + '-error' }
    : { id }
}

export function FieldError({ id, error }: { id?: string; error: FormError | null }) {
  if (!error || error.field !== id) return null
  return (
    <p id={id && id + '-error'} role="alert" className={id ? 'text-xs text-destructive' : 'text-sm text-destructive'}>
      {error.message}
    </p>
  )
}

/** Focus the input after validation so the message is read together with its label. */
export function focusField(id: string) {
  document.getElementById(id)?.focus()
}
