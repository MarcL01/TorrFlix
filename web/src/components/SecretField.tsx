import { Button, Description, FieldError, Input, Label, TextField } from '@heroui/react'
import { KeyRound, Pencil, X } from 'lucide-react'
import { useState } from 'react'

/**
 * A write-only secret. Once saved, the server only says how long it is, so all you
 * see is a mask; "Replace" swaps in an empty field for a new value. There is
 * deliberately no way to reveal or edit what's stored.
 */
export function SecretField({
  name,
  label,
  savedLength,
  value,
  onChange,
  placeholder,
  description,
  isRequired,
}: {
  name: string
  label: string
  /** Length of the saved secret; 0 when none is saved. */
  savedLength: number
  value: string
  onChange: (v: string) => void
  placeholder?: string
  description?: React.ReactNode
  isRequired?: boolean
}) {
  const [replacing, setReplacing] = useState(false)
  const saved = savedLength > 0

  if (saved && !replacing)
    return (
      <div className="flex flex-col gap-1">
        <span className="text-sm font-medium">{label}</span>
        <div className="flex items-center gap-2">
          <div
            role="img"
            aria-label={`${label} saved`}
            className="flex h-10 min-w-0 flex-1 items-center gap-2 overflow-hidden rounded-xl bg-surface-secondary px-3 ring-1 ring-white/5"
          >
            <KeyRound className="size-4 shrink-0 text-muted" />
            <span className="truncate font-mono text-sm tracking-widest text-muted select-none" aria-hidden>
              {'•'.repeat(Math.min(savedLength, 64))}
            </span>
          </div>
          <Button variant="secondary" onPress={() => setReplacing(true)}>
            <Pencil className="size-4" />
            Replace
          </Button>
        </div>
        {description && <p className="text-xs text-muted">{description}</p>}
      </div>
    )

  return (
    <TextField name={name} type="password" value={value} onChange={onChange} isRequired={isRequired ?? !saved}>
      <Label>{label}</Label>
      <div className="flex items-center gap-2">
        <Input
          className="min-w-0 flex-1"
          placeholder={saved ? 'Enter the new value' : placeholder}
          autoComplete="off"
          autoFocus={replacing}
          spellCheck={false}
          // Keep password managers from saving or filling API keys.
          data-1p-ignore
          data-lpignore="true"
          data-bwignore
        />
        {replacing && (
          <Button
            variant="ghost"
            aria-label="Keep the saved value"
            onPress={() => {
              onChange('')
              setReplacing(false)
            }}
          >
            <X className="size-4" />
            Cancel
          </Button>
        )}
      </div>
      {description && <Description>{description}</Description>}
      <FieldError />
    </TextField>
  )
}
