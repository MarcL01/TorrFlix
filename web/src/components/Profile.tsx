import { Button, InputOTP, Input, Label, Modal, REGEXP_ONLY_DIGITS, Spinner, TextField, toast } from '@heroui/react'
import { Lock, LockOpen, Trash2, UserRound } from 'lucide-react'
import { useState } from 'react'
import { ApiError } from '@/data/client'
import { useCreateProfile, useDeleteProfile, useSelectProfile, useUpdateProfile } from '@/data/hooks'
import { AVATAR_COLORS, AVATAR_PICTURES, type AvatarColor, type AvatarKey, type AvatarPicture, type Profile } from '@/data/types'
import { cn } from '@/lib/format'

const GRADIENT: Record<AvatarColor, string> = {
  crimson: 'linear-gradient(145deg, oklch(0.64 0.22 24), oklch(0.4 0.17 16))',
  amber: 'linear-gradient(145deg, oklch(0.82 0.16 78), oklch(0.58 0.16 48))',
  emerald: 'linear-gradient(145deg, oklch(0.74 0.17 155), oklch(0.46 0.12 168))',
  sky: 'linear-gradient(145deg, oklch(0.74 0.14 228), oklch(0.46 0.15 258))',
  violet: 'linear-gradient(145deg, oklch(0.64 0.2 295), oklch(0.4 0.18 282))',
  rose: 'linear-gradient(145deg, oklch(0.74 0.17 2), oklch(0.48 0.18 348))',
  teal: 'linear-gradient(145deg, oklch(0.74 0.12 190), oklch(0.44 0.09 205))',
  slate: 'linear-gradient(145deg, oklch(0.62 0.03 260), oklch(0.34 0.03 262))',
}

// Small enough that Vite inlines them: the picker shows all 24 with no requests.
const PICTURE_URLS = import.meta.glob<string>('../assets/avatars/*.svg', { eager: true, query: '?url', import: 'default' })
const pictureURL = (k: AvatarPicture) => PICTURE_URLS[`../assets/avatars/${k}.svg`]
const isPicture = (a: AvatarKey): a is AvatarPicture => (AVATAR_PICTURES as readonly string[]).includes(a)
const avatarLabel = (a: AvatarKey) => a[0].toUpperCase() + a.slice(1)

/**
 * A profile's square avatar: an illustrated character, or a gradient tile
 * with the profile's initial (scaled with the tile's own width).
 */
export function ProfileAvatar({
  name,
  avatar,
  className,
  locked,
}: {
  name: string
  avatar: AvatarKey
  className?: string
  locked?: boolean
}) {
  return (
    <span
      aria-hidden
      className={cn('@container relative grid aspect-square place-items-center overflow-hidden rounded-md shadow-lg shadow-black/40', className)}
      style={isPicture(avatar) ? undefined : { background: GRADIENT[avatar] ?? GRADIENT.crimson }}
    >
      {isPicture(avatar) ? (
        <img src={pictureURL(avatar)} alt="" draggable={false} className="absolute inset-0 size-full select-none" />
      ) : (
        <>
          <span className="absolute inset-0 bg-[radial-gradient(circle_at_30%_20%,rgb(255_255_255/0.28),transparent_55%)]" />
          <span className="relative select-none text-[46cqw] font-black uppercase leading-none text-white drop-shadow-[0_2px_6px_rgb(0_0_0/0.35)]">
            {[...name.trim()][0] ?? '?'}
          </span>
        </>
      )}
      {locked && (
        <span className="absolute bottom-[6%] right-[6%] grid size-[24cqw] min-h-4 min-w-4 place-items-center rounded-full bg-black/55 backdrop-blur">
          <Lock className="size-[60%] text-white" />
        </span>
      )}
    </span>
  )
}

/** Four big digit boxes. */
export function PinInput({
  value,
  onChange,
  onComplete,
  isInvalid,
  isDisabled,
  autoFocus,
  label = 'PIN',
}: {
  value: string
  onChange: (v: string) => void
  onComplete?: (v: string) => void
  isInvalid?: boolean
  isDisabled?: boolean
  autoFocus?: boolean
  label?: string
}) {
  return (
    <InputOTP
      aria-label={label}
      maxLength={4}
      pattern={REGEXP_ONLY_DIGITS}
      inputMode="numeric"
      autoComplete="off"
      value={value}
      onChange={onChange}
      onComplete={onComplete}
      isInvalid={isInvalid}
      isDisabled={isDisabled}
      autoFocus={autoFocus}
    >
      <InputOTP.Group className="gap-3">
        {[0, 1, 2, 3].map((i) => (
          <InputOTP.Slot key={i} index={i} className="size-14 rounded-xl text-2xl font-bold" />
        ))}
      </InputOTP.Group>
    </InputOTP>
  )
}

/** The server's detail as a sentence ("too many … in 5 minutes" → "Too many … in 5 minutes."). */
const sentence = (s: string) => s[0].toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.')

function errorText(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.type === 'invalid-pin') return 'Wrong PIN. Try again.'
    // Locked after too many wrong PINs: the server says for how long.
    if (e.type === 'pin-locked') return e.detail ? sentence(e.detail) : 'Too many incorrect PINs. Try again later.'
    if (e.type === 'rate-limited') return e.detail ? sentence(e.detail) : 'Too many attempts. Wait a minute and try again.'
    if (e.type === 'profile-name-taken') return 'Another profile already uses that name.'
    if (e.type === 'profile-limit') return 'You can have up to 8 profiles.'
    return e.message
  }
  return e instanceof Error ? e.message : 'Something went wrong.'
}

/** "Enter PIN" prompt shown when picking a locked profile. */
export function PinModal({
  profile,
  onOpenChange,
  onSelected,
}: {
  profile: Profile | null
  onOpenChange: (open: boolean) => void
  onSelected: (p: Profile) => void
}) {
  const select = useSelectProfile()
  const [pin, setPin] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const submit = (v: string) => {
    if (!profile || v.length !== 4) return
    setErr(null)
    select.mutate(
      { id: profile.id, pin: v },
      {
        onSuccess: onSelected,
        onError: (e) => {
          setErr(errorText(e))
          setPin('')
        },
      },
    )
  }
  return (
    <Modal.Backdrop isOpen={profile != null} onOpenChange={onOpenChange} className="bg-black/80 backdrop-blur-sm">
      <Modal.Container placement="center">
        <Modal.Dialog className="border border-white/10 sm:max-w-sm">
          <Modal.CloseTrigger />
          {profile && (
            <Modal.Body className="flex flex-col items-center gap-5 py-6 text-center">
              <ProfileAvatar name={profile.name} avatar={profile.avatar} className="w-20" />
              <div className="space-y-1">
                <Modal.Heading className="text-xl font-bold">Profile lock is on</Modal.Heading>
                <p className="text-sm text-muted">Enter the PIN for {profile.name}.</p>
              </div>
              <div className={cn(err && 'animate-[shake_0.35s_ease-in-out]')} key={err ?? 'ok'}>
                <PinInput value={pin} onChange={setPin} onComplete={submit} isInvalid={!!err} isDisabled={select.isPending} autoFocus />
              </div>
              <p role="alert" className="min-h-5 text-sm font-medium text-danger">
                {select.isPending ? <Spinner size="sm" /> : err}
              </p>
            </Modal.Body>
          )}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function AvatarChoice({
  avatar,
  name,
  selected,
  onSelect,
  label,
}: {
  avatar: AvatarKey
  name: string
  selected: boolean
  onSelect: (a: AvatarKey) => void
  label: string
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={selected}
      onClick={() => onSelect(avatar)}
      className={cn(
        'rounded-md ring-offset-2 ring-offset-overlay transition outline-none focus-visible:ring-2 focus-visible:ring-accent',
        selected ? 'ring-2 ring-white' : 'opacity-75 hover:scale-105 hover:opacity-100',
      )}
    >
      <ProfileAvatar name={name || '?'} avatar={avatar} className="w-full shadow-none" />
    </button>
  )
}

type PinMode = 'keep' | 'set' | 'remove'

/** Create a profile (profile = undefined) or edit one. */
export function ProfileFormModal({
  profile,
  isOpen,
  onOpenChange,
  canDelete,
}: {
  profile?: Profile
  isOpen: boolean
  onOpenChange: (open: boolean) => void
  canDelete?: boolean
}) {
  const create = useCreateProfile()
  const update = useUpdateProfile()
  const del = useDeleteProfile()
  const editing = profile != null
  const [name, setName] = useState(profile?.name ?? '')
  const [avatar, setAvatar] = useState<AvatarKey>(() => profile?.avatar ?? AVATAR_PICTURES[Math.floor(Math.random() * AVATAR_PICTURES.length)])
  const [pinMode, setPinMode] = useState<PinMode>(editing ? 'keep' : 'remove')
  const [pin, setPin] = useState('')
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  const busy = create.isPending || update.isPending || del.isPending
  const trimmed = name.trim()
  const valid = trimmed.length > 0 && trimmed.length <= 24 && (pinMode !== 'set' || pin.length === 4)

  const save = () => {
    if (!valid) return
    setErr(null)
    const done = {
      onSuccess: () => {
        toast(editing ? 'Profile updated' : `Added ${trimmed}`, { variant: 'success' })
        onOpenChange(false)
      },
      onError: (e: unknown) => setErr(errorText(e)),
    }
    if (editing) {
      update.mutate(
        {
          id: profile.id,
          ...(trimmed !== profile.name && { name: trimmed }),
          ...(avatar !== profile.avatar && { avatar }),
          ...(pinMode === 'set' ? { pin } : pinMode === 'remove' && profile.hasPin ? { pin: '' } : {}),
        },
        done,
      )
    } else {
      create.mutate({ name: trimmed, avatar, ...(pinMode === 'set' && { pin }) }, done)
    }
  }

  return (
    <Modal.Backdrop isOpen={isOpen} onOpenChange={onOpenChange}>
      <Modal.Container placement="center" scroll="outside">
        <Modal.Dialog className="sm:max-w-md">
          <Modal.CloseTrigger />
          <Modal.Header>
            <Modal.Heading className="text-xl font-bold">{editing ? 'Edit profile' : 'Add profile'}</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="space-y-6">
            <div className="flex items-center gap-4">
              <ProfileAvatar name={trimmed || '?'} avatar={avatar} className="w-20 shrink-0" locked={pinMode === 'set' || (pinMode === 'keep' && profile?.hasPin)} />
              <TextField className="min-w-0 flex-1" value={name} onChange={setName} isRequired maxLength={24} autoFocus={!editing}>
                <Label>Name</Label>
                <Input placeholder="e.g. Sam" />
              </TextField>
            </div>

            <fieldset>
              <legend className="mb-2 text-sm font-medium">Avatar</legend>
              <div className="grid grid-cols-6 gap-2">
                {AVATAR_PICTURES.map((a) => (
                  <AvatarChoice key={a} avatar={a} name={trimmed} selected={avatar === a} onSelect={setAvatar} label={avatarLabel(a)} />
                ))}
              </div>
              <p className="mt-4 mb-2 text-xs text-muted">Or your initial on a colour</p>
              <div className="grid grid-cols-8 gap-2">
                {AVATAR_COLORS.map((a) => (
                  <AvatarChoice key={a} avatar={a} name={trimmed} selected={avatar === a} onSelect={setAvatar} label={`Initial on ${a}`} />
                ))}
              </div>
            </fieldset>

            <fieldset className="space-y-3">
              <legend className="mb-2 text-sm font-medium">Profile lock</legend>
              {pinMode === 'set' ? (
                <div className="space-y-3">
                  <PinInput value={pin} onChange={setPin} label="New PIN" autoFocus />
                  <p className="text-xs text-muted">A 4-digit PIN is needed to open this profile.</p>
                  <Button size="sm" variant="ghost" onPress={() => { setPinMode(editing && profile.hasPin ? 'keep' : 'remove'); setPin('') }}>
                    {editing && profile.hasPin ? 'Keep current PIN' : 'Skip PIN'}
                  </Button>
                </div>
              ) : (
                <div className="flex flex-wrap items-center gap-2">
                  {pinMode === 'keep' && profile?.hasPin ? (
                    <>
                      <span className="mr-auto inline-flex items-center gap-1.5 text-sm text-muted">
                        <Lock className="size-4" /> Locked with a PIN
                      </span>
                      <Button size="sm" variant="secondary" onPress={() => setPinMode('set')}>
                        Change PIN
                      </Button>
                      <Button size="sm" variant="ghost" onPress={() => setPinMode('remove')}>
                        <LockOpen className="size-4" /> Remove
                      </Button>
                    </>
                  ) : (
                    <>
                      <span className="mr-auto inline-flex items-center gap-1.5 text-sm text-muted">
                        <LockOpen className="size-4" /> {profile?.hasPin ? 'PIN will be removed' : 'No PIN'}
                      </span>
                      <Button size="sm" variant="secondary" onPress={() => setPinMode('set')}>
                        <Lock className="size-4" /> {profile?.hasPin ? 'Set a new PIN' : 'Add a PIN'}
                      </Button>
                    </>
                  )}
                </div>
              )}
            </fieldset>

            {err && (
              <p role="alert" className="text-sm font-medium text-danger">
                {err}
              </p>
            )}
          </Modal.Body>
          <Modal.Footer className="flex-wrap">
            {editing && canDelete && (
              <Button
                variant={confirmDelete ? 'danger' : 'danger-soft'}
                className="mr-auto"
                isDisabled={busy}
                onPress={() => {
                  if (!confirmDelete) return setConfirmDelete(true)
                  del.mutate(profile.id, {
                    onSuccess: () => {
                      toast(`Deleted ${profile.name}`, { description: 'Their watch history was removed. Downloads are kept.' })
                      onOpenChange(false)
                    },
                    onError: (e) => setErr(errorText(e)),
                  })
                }}
              >
                <Trash2 className="size-4" /> {confirmDelete ? 'Confirm delete' : 'Delete'}
              </Button>
            )}
            <Button variant="secondary" slot="close">
              Cancel
            </Button>
            <Button onPress={save} isDisabled={!valid || busy}>
              {busy ? <Spinner size="sm" color="current" /> : <UserRound className="size-4" />}
              {editing ? 'Save' : 'Add profile'}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}
