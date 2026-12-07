import { Button, Chip, Description, FieldError, Form, Input, Label, ListBox, Select, Spinner, TextField } from '@heroui/react'
import { ArrowLeft, Check, CircleAlert, KeyRound, Lock, RefreshCw, ShieldCheck, ShieldOff, TriangleAlert } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Navigate } from 'react-router'
import { ApiError } from '@/data/client'
import { useCheckDir, useSetup, useSetupInterfaces, useSetupStatus } from '@/data/hooks'
import type { DirCheck, SetupConfig, SetupConfigInput, SetupField } from '@/data/types'
import { bytes, cn } from '@/lib/format'
import { Shell } from './Auth'
import { Marquee } from '@/components/Marquee'

const ENV: Record<SetupField, string> = {
  authDisabled: 'TORRFLIX_AUTH_DISABLED',
  interface: 'TORRFLIX_TORRENT_INTERFACE',
  downloadsDir: 'TORRFLIX_TORRENT_DOWNLOADS_DIR',
  cacheDir: 'TORRFLIX_TORRENT_CACHE_DIR',
  cacheMax: 'TORRFLIX_TORRENT_PLAYS_CACHE_MAX',
}

const GiB = 2 ** 30
const SIZE_UNITS: [string, number][] = [
  ['tib', 2 ** 40], ['gib', GiB], ['mib', 2 ** 20], ['kib', 2 ** 10],
  ['tb', 1e12], ['gb', 1e9], ['mb', 1e6], ['kb', 1e3],
  ['t', 2 ** 40], ['g', GiB], ['m', 2 ** 20], ['k', 2 ** 10], ['b', 1],
]

/** Mirrors the server's ParseSize: "20GiB", "500M", "1024". */
function parseSize(s: string): number | null {
  let t = s.trim().toLowerCase()
  let mult = 1
  for (const [suf, m] of SIZE_UNITS) {
    if (t.endsWith(suf)) {
      mult = m
      t = t.slice(0, -suf.length).trim()
      break
    }
  }
  return /^\d+(\.\d+)?$/.test(t) ? Number(t) * mult : null
}

function useDebounced<T>(value: T, ms = 350) {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

// Which step a server-side validation error belongs to.
const ERROR_STEP: Record<string, number> = {
  'invalid-downloadsDir': 1,
  'invalid-cacheDir': 1,
  'invalid-cacheMax': 1,
  'invalid-interface': 2,
}

export function SetupPage() {
  const status = useSetupStatus()
  const setup = useSetup()
  if (status.data && !status.data.needsSetup) return <Navigate to={setup.isSuccess ? '/settings' : '/'} replace />
  if (!status.data)
    return (
      <div className="grid min-h-dvh place-items-center">
        <Spinner size="lg" color="accent" />
      </div>
    )
  return <Wizard config={status.data.config} authDisabled={status.data.authDisabled} setup={setup} />
}

function Wizard({ config: cfg, authDisabled, setup }: { config?: SetupConfig; authDisabled: boolean; setup: ReturnType<typeof useSetup> }) {
  const locked = (f: SetupField) => !!cfg?.locked.includes(f)
  const steps = cfg ? ['Sign-in', 'Storage', 'Network'] : ['Account']
  const [step, setStep] = useState(0)

  const [authMode, setAuthMode] = useState<'password' | 'none'>((cfg ? cfg.authDisabled : authDisabled) ? 'none' : 'password')
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [profileName, setProfileName] = useState('')

  const [downloadsDir, setDownloadsDir] = useState(cfg?.downloadsDir ?? '')
  const [cacheDir, setCacheDir] = useState(cfg?.cacheDir ?? '')
  const [cacheMax, setCacheMax] = useState(cfg?.cacheMax ?? '20GiB')
  const [iface, setIface] = useState(cfg?.interface ?? '')

  const dlDeb = useDebounced(downloadsDir)
  const cacheDeb = useDebounced(cacheDir)
  const dlCheck = useCheckDir(dlDeb, !!cfg && !locked('downloadsDir'))
  const cacheCheck = useCheckDir(cacheDeb, !!cfg && !locked('cacheDir'))

  const errType = setup.error instanceof ApiError ? setup.error.type : undefined

  const accountOk = authMode === 'none' || (username.trim() !== '' && password.length >= 10 && password === confirm)
  const dirOk = (f: SetupField, value: string, deb: string, q: ReturnType<typeof useCheckDir>) =>
    locked(f) || (value === deb && !q.isPlaceholderData && !!q.data && q.data.writable && !q.data.problem)
  const size = parseSize(cacheMax)
  const sizeOk = locked('cacheMax') || (size != null && size >= GiB)
  const storageOk = dirOk('downloadsDir', downloadsDir, dlDeb, dlCheck) && dirOk('cacheDir', cacheDir, cacheDeb, cacheCheck) && sizeOk
  const stepOk = [accountOk, storageOk, true][step]
  const last = step === steps.length - 1

  const submit = () => {
    const config: SetupConfigInput = {}
    if (cfg) {
      if (!locked('authDisabled')) config.authDisabled = authMode === 'none'
      if (!locked('interface')) config.interface = iface.trim()
      if (!locked('downloadsDir')) config.downloadsDir = downloadsDir.trim()
      if (!locked('cacheDir')) config.cacheDir = cacheDir.trim()
      if (!locked('cacheMax')) config.cacheMax = cacheMax.trim()
    }
    setup.mutate(
      {
        ...(authMode === 'password' && { username: username.trim(), password }),
        ...(profileName.trim() && { profileName: profileName.trim() }),
        ...(cfg && { config }),
      },
      // Server-side validation errors send you back to the step they belong to.
      { onError: (e) => setStep(ERROR_STEP[e instanceof ApiError ? (e.type ?? '') : ''] ?? 0) },
    )
  }

  if (setup.isPending && cfg) {
    return (
      <Shell title="Finishing setup" subtitle="Saving your settings and restarting TorrFlix with them.">
        <div className="flex flex-col items-center gap-4 py-6 text-center">
          <Spinner size="lg" color="accent" />
          <p className="text-sm text-white/60">
            Writing <code className="break-all rounded bg-white/5 px-1.5 py-0.5 text-white/80">{cfg.path}</code>
          </p>
        </div>
      </Shell>
    )
  }

  const subtitle = !cfg
    ? 'Create the admin account and your owner profile. You’ll connect Prowlarr next.'
    : [
        'Choose how people sign in to this server.',
        'Where TorrFlix keeps downloads and what you stream.',
        'Optionally keep all torrent traffic on your VPN.',
      ][step]

  return (
    <Shell title={cfg ? 'Set up TorrFlix' : 'Welcome to TorrFlix'} subtitle={subtitle} wide={!!cfg}>
      {cfg && <Stepper steps={steps} current={step} />}
      <Form
        className="space-y-5"
        validationBehavior="aria"
        onSubmit={(e) => {
          e.preventDefault()
          if (!stepOk) return
          if (last) submit()
          else setStep(step + 1)
        }}
      >
        {step === 0 && (
          <div className="space-y-4">
            {cfg && (
              <AuthChoice
                value={authMode}
                onChange={setAuthMode}
                locked={locked('authDisabled')}
              />
            )}
            {authMode === 'password' ? (
              <>
                <TextField isRequired name="username" value={username} onChange={setUsername} autoComplete="username">
                  <Label>Username</Label>
                  <Input />
                </TextField>
                <TextField
                  isRequired
                  name="password"
                  type="password"
                  value={password}
                  onChange={setPassword}
                  autoComplete="new-password"
                  validate={(v) => (v.length && v.length < 10 ? 'Use at least 10 characters' : null)}
                >
                  <Label>Password</Label>
                  <Input />
                  <Description>At least 10 characters. Stored as an Argon2id hash.</Description>
                  <FieldError />
                </TextField>
                <TextField
                  isRequired
                  name="confirm"
                  type="password"
                  value={confirm}
                  onChange={setConfirm}
                  autoComplete="new-password"
                  validate={(v) => (v && v !== password ? 'Passwords don’t match' : null)}
                >
                  <Label>Confirm password</Label>
                  <Input />
                  <FieldError />
                </TextField>
              </>
            ) : null}
            <TextField name="profileName" value={profileName} onChange={setProfileName} maxLength={24}>
              <Label>Your profile name</Label>
              <Input placeholder={authMode === 'password' ? username.trim().slice(0, 24) || 'admin' : 'Owner'} />
              <Description>Shown on “Who’s watching?”. You can add more profiles later.</Description>
            </TextField>
          </div>
        )}

        {cfg && step === 1 && (
          <div className="space-y-5">
            <DirField
              label="Downloads folder"
              hint="Finished downloads are kept here for good."
              value={downloadsDir}
              onChange={setDownloadsDir}
              check={dlCheck.data}
              checking={downloadsDir !== dlDeb || dlCheck.isFetching}
              lockedBy={locked('downloadsDir') ? ENV.downloadsDir : undefined}
            />
            <DirField
              label="Streaming cache folder"
              hint="What you watch without downloading. A fast drive helps; it’s cleaned up automatically."
              value={cacheDir}
              onChange={setCacheDir}
              check={cacheCheck.data}
              checking={cacheDir !== cacheDeb || cacheCheck.isFetching}
              lockedBy={locked('cacheDir') ? ENV.cacheDir : undefined}
            />
            <CacheSize
              value={cacheMax}
              onChange={setCacheMax}
              size={size}
              free={cacheCheck.data?.freeBytes}
              lockedBy={locked('cacheMax') ? ENV.cacheMax : undefined}
            />
          </div>
        )}

        {cfg && step === 2 && (
          <InterfacePicker value={iface} onChange={setIface} lockedBy={locked('interface') ? ENV.interface : undefined} />
        )}

        {setup.error && (ERROR_STEP[errType ?? ''] ?? 0) === step && (
          <p className="flex items-start gap-2 rounded-lg bg-danger/10 px-3 py-2 text-sm text-danger" role="alert">
            <CircleAlert className="mt-0.5 size-4 shrink-0" />
            {setup.error.message}
          </p>
        )}

        <div className="flex gap-3 pt-1">
          {step > 0 && (
            <Button variant="secondary" size="lg" onPress={() => setStep(step - 1)} isDisabled={setup.isPending}>
              <ArrowLeft className="size-4" />
              Back
            </Button>
          )}
          <Button type="submit" fullWidth size="lg" className="font-bold" isDisabled={setup.isPending || !stepOk}>
            {setup.isPending && <Spinner size="sm" color="current" />}
            {!last ? 'Continue' : cfg ? 'Finish setup' : 'Create account'}
          </Button>
        </div>
        {cfg && last && (
          <p className="text-center text-xs text-white/40">
            Saved to <span className="break-all text-white/60">{cfg.path}</span>. You can edit it later and restart.
          </p>
        )}
      </Form>
    </Shell>
  )
}

function Stepper({ steps, current }: { steps: string[]; current: number }) {
  return (
    <ol className="mb-6 flex items-center gap-2" aria-label="Setup steps">
      {steps.map((s, i) => (
        <li key={s} className="flex flex-1 items-center gap-2" aria-current={i === current ? 'step' : undefined}>
          <span
            className={cn(
              'grid size-7 shrink-0 place-items-center rounded-full text-xs font-bold transition-colors',
              i < current ? 'bg-brand text-white' : i === current ? 'bg-white text-black' : 'bg-white/10 text-white/50',
            )}
          >
            {i < current ? <Check className="size-4" /> : i + 1}
          </span>
          <span className={cn('truncate text-sm', i === current ? 'font-semibold text-white' : 'text-white/50')}>{s}</span>
          {i < steps.length - 1 && <span className="h-px min-w-3 flex-1 bg-white/10" />}
        </li>
      ))}
    </ol>
  )
}

function LockedNote({ env }: { env: string }) {
  return (
    <p className="flex items-center gap-1.5 text-xs text-white/50">
      <Lock className="size-3.5" />
      Set by the <code className="text-white/70">{env}</code> environment variable.
    </p>
  )
}

function AuthChoice({ value, onChange, locked }: { value: 'password' | 'none'; onChange: (v: 'password' | 'none') => void; locked: boolean }) {
  const options = [
    { key: 'password' as const, icon: KeyRound, title: 'Sign in with a password', text: 'Recommended. One admin account; everyone else gets profiles.' },
    { key: 'none' as const, icon: ShieldOff, title: 'No sign-in', text: 'Only behind a reverse proxy that does its own authentication.' },
  ]
  return (
    <div className="space-y-2">
      <div role="radiogroup" aria-label="Sign-in" className="grid gap-2 sm:grid-cols-2">
        {options.map((o) => {
          const on = value === o.key
          return (
            <button
              key={o.key}
              type="button"
              role="radio"
              aria-checked={on}
              disabled={locked && !on}
              onClick={() => onChange(o.key)}
              className={cn(
                'flex flex-col gap-1.5 rounded-xl border p-3.5 text-left transition-colors disabled:opacity-40',
                on ? 'border-brand bg-brand/10' : 'border-white/10 hover:border-white/25 hover:bg-white/5',
              )}
            >
              <span className="flex items-center gap-2 text-sm font-semibold">
                <o.icon className={cn('size-4', on ? 'text-brand-bright' : 'text-white/60')} />
                {o.title}
              </span>
              <span className="text-xs leading-relaxed text-white/55">{o.text}</span>
            </button>
          )
        })}
      </div>
      {locked && <LockedNote env={ENV.authDisabled} />}
      {value === 'none' && (
        <p className="flex items-start gap-2 rounded-lg bg-warning/10 px-3 py-2 text-xs leading-relaxed text-warning">
          <TriangleAlert className="mt-0.5 size-3.5 shrink-0" />
          Anyone who can reach TorrFlix gets full control, including settings and deleting downloads.
        </p>
      )}
    </div>
  )
}

function DirField({
  label,
  hint,
  value,
  onChange,
  check,
  checking,
  lockedBy,
}: {
  label: string
  hint: string
  value: string
  onChange: (v: string) => void
  check?: DirCheck
  checking: boolean
  lockedBy?: string
}) {
  let status: React.ReactNode = null
  if (lockedBy) status = <LockedNote env={lockedBy} />
  else if (!value.trim()) status = null
  else if (checking && !check) status = <span className="text-xs text-white/40">Checking…</span>
  else if (check?.problem)
    status = (
      <span className="flex items-center gap-1.5 text-xs text-danger">
        <CircleAlert className="size-3.5 shrink-0" />
        {check.problem}
      </span>
    )
  else if (check)
    status = (
      <span className={cn('flex items-center gap-1.5 text-xs text-success', checking && 'opacity-60')}>
        <Check className="size-3.5 shrink-0" />
        {check.exists ? 'Folder is writable' : 'Will be created'}
        {check.freeBytes >= 0 && <span className="text-white/50">· {bytes(check.freeBytes)} free</span>}
      </span>
    )
  return (
    <TextField value={value} onChange={onChange} isDisabled={!!lockedBy} isRequired>
      <Label>{label}</Label>
      <Input className="font-mono text-sm" spellCheck={false} autoCorrect="off" autoCapitalize="off" />
      <Description>{hint}</Description>
      <div className="min-h-4" aria-live="polite">
        {status}
      </div>
    </TextField>
  )
}

const PRESETS = [10, 20, 50, 100]

function CacheSize({
  value,
  onChange,
  size,
  free,
  lockedBy,
}: {
  value: string
  onChange: (v: string) => void
  size: number | null
  free?: number
  lockedBy?: string
}) {
  const tooBig = size != null && free != null && free >= 0 && size > free
  return (
    <TextField
      value={value}
      onChange={onChange}
      isDisabled={!!lockedBy}
      isRequired
      validate={() => (size == null ? 'Use a size like 20GiB' : size < GiB ? 'At least 1 GiB' : null)}
    >
      <Label>Streaming cache size</Label>
      <div className="flex flex-wrap items-center gap-2">
        <Input className="w-28 font-mono text-sm" spellCheck={false} />
        {!lockedBy &&
          PRESETS.map((g) => {
            const on = size === g * GiB
            return (
              <button
                key={g}
                type="button"
                onClick={() => onChange(`${g}GiB`)}
                aria-pressed={on}
                className={cn(
                  'rounded-full border px-3 py-1 text-xs font-medium transition-colors',
                  on ? 'border-brand bg-brand/15 text-white' : 'border-white/10 text-white/60 hover:border-white/25',
                )}
              >
                {g} GB
              </button>
            )
          })}
      </div>
      <Description>Oldest streams are removed once the cache grows past this.</Description>
      <FieldError />
      {lockedBy ? (
        <LockedNote env={lockedBy} />
      ) : (
        tooBig && (
          <p className="flex items-center gap-1.5 text-xs text-warning">
            <TriangleAlert className="size-3.5" />
            Larger than the {bytes(free)} free on that drive.
          </p>
        )
      )}
    </TextField>
  )
}

function addressSummary(a: string[]) {
  if (!a.length) return 'not connected'
  return a.slice(0, 2).join(', ') + (a.length > 2 ? ` +${a.length - 2} more` : '')
}

const NONE = '__none__'
const CUSTOM = '__custom__'

function InterfacePicker({ value, onChange, lockedBy }: { value: string; onChange: (v: string) => void; lockedBy?: string }) {
  const q = useSetupInterfaces(!lockedBy)
  const list = q.data ?? []
  const known = list.some((i) => i.name === value)
  const [custom, setCustom] = useState(value !== '' && !lockedBy && q.isSuccess && !known)
  const key = lockedBy ? value || NONE : custom ? CUSTOM : value || NONE
  const selected = list.find((i) => i.name === value)
  const vpn = list.find((i) => i.vpn && i.up)

  return (
    <div className="space-y-4">
      <div className="flex items-end gap-2">
        <Select
          className="min-w-0 flex-1"
          selectedKey={key}
          isDisabled={!!lockedBy}
          onSelectionChange={(k) => {
            const s = String(k)
            setCustom(s === CUSTOM)
            if (s === NONE) onChange('')
            else if (s !== CUSTOM) onChange(s)
          }}
        >
          <Label>Torrent network interface</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover className="w-(--trigger-width)">
            <ListBox>
              <ListBox.Item id={NONE} textValue="Default route">
                <div className="flex flex-col">
                  <span>None, use the default route</span>
                  <span className="text-xs text-white/45">Your normal internet connection</span>
                </div>
                <ListBox.ItemIndicator />
              </ListBox.Item>
              {lockedBy && value && !known ? (
                <ListBox.Item id={value} textValue={value}>
                  {value}
                </ListBox.Item>
              ) : null}
              {list.map((i) => (
                <ListBox.Item key={i.name} id={i.name} textValue={i.name}>
                  <div className="flex min-w-0 flex-col">
                    <span className="flex items-center gap-2">
                      <Marquee>{i.name}</Marquee>
                      {i.vpn && (
                        <Chip size="sm" color="success" variant="soft">
                          VPN
                        </Chip>
                      )}
                      {!i.up && (
                        <Chip size="sm" variant="tertiary">
                          down
                        </Chip>
                      )}
                    </span>
                    <Marquee className="text-xs text-white/45">{addressSummary(i.addresses)}</Marquee>
                  </div>
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
              <ListBox.Item id={CUSTOM} textValue="Other">
                <div className="flex flex-col">
                  <span>Other…</span>
                  <span className="text-xs text-white/45">Type a name, e.g. a VPN that isn’t connected yet</span>
                </div>
                <ListBox.ItemIndicator />
              </ListBox.Item>
            </ListBox>
          </Select.Popover>
        </Select>
        {!lockedBy && (
          <Button isIconOnly variant="secondary" aria-label="Refresh interfaces" onPress={() => q.refetch()} isDisabled={q.isFetching}>
            <RefreshCw className={cn('size-4', q.isFetching && 'animate-spin')} />
          </Button>
        )}
      </div>
      {lockedBy && <LockedNote env={lockedBy} />}

      {custom && !lockedBy && (
        <TextField value={value} onChange={onChange} isRequired autoFocus>
          <Label>Interface name</Label>
          <Input className="font-mono text-sm" placeholder="wg0" spellCheck={false} />
          <Description>Exactly as your system names it (e.g. wg0, tun0, utun4, ProtonVPN).</Description>
        </TextField>
      )}

      {value ? (
        <div className="space-y-2">
          <p className="flex items-start gap-2 rounded-lg bg-success/10 px-3 py-2 text-xs leading-relaxed text-success">
            <ShieldCheck className="mt-0.5 size-3.5 shrink-0" />
            All torrent traffic (peers, trackers, DHT and their DNS lookups) uses {value} only. If it drops, torrents wait
            instead of falling back to your normal connection.
          </p>
          {(!selected || !selected.up) && q.isSuccess && (
            <p className="flex items-start gap-2 rounded-lg bg-warning/10 px-3 py-2 text-xs leading-relaxed text-warning">
              <TriangleAlert className="mt-0.5 size-3.5 shrink-0" />
              {selected
                ? `${value} isn’t connected right now, so torrents will wait until it is.`
                : `TorrFlix can’t see ${value} right now. Check the spelling; if it’s a VPN that isn’t connected yet, torrents will wait for it.`}
            </p>
          )}
        </div>
      ) : (
        <p className="text-xs leading-relaxed text-white/50">
          {vpn
            ? `${vpn.name} looks like a VPN. Select it to keep torrent traffic on it, with a kill switch.`
            : 'Using a VPN? Select its interface to keep torrent traffic on it, with a kill switch.'}{' '}
          Searching, artwork and streaming to your devices aren’t affected.
        </p>
      )}
    </div>
  )
}
