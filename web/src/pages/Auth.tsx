import { Button, Card, Description, FieldError, Form, Input, Label, Spinner, TextField } from '@heroui/react'
import { useState } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router'
import { Logo } from '@/components/Brand'
import { useLogin, useSetup, useSetupStatus } from '@/data/hooks'

/** CSS-only cinematic backdrop — no artwork is fetched before sign-in. */
function Backdrop() {
  const tiles = Array.from({ length: 48 }, (_, i) => {
    const h = (i * 47) % 360
    return `linear-gradient(160deg, oklch(0.34 0.07 ${h}) 0%, oklch(0.16 0.03 ${(h + 50) % 360}) 100%)`
  })
  return (
    <div aria-hidden className="fixed inset-0 overflow-hidden">
      <div className="absolute -inset-[20%] grid rotate-[-8deg] grid-cols-8 gap-3 opacity-50">
        {tiles.map((bg, i) => (
          <div key={i} className="aspect-[2/3] rounded-lg" style={{ background: bg }} />
        ))}
      </div>
      <div className="absolute inset-0 bg-[radial-gradient(ellipse_at_center,oklch(0.145_0.004_285/0.55)_0%,oklch(0.145_0.004_285/0.92)_55%,var(--background)_100%)]" />
      <div className="absolute left-1/2 top-[38%] size-[46rem] -translate-x-1/2 -translate-y-1/2 rounded-full bg-brand/20 blur-[140px]" />
    </div>
  )
}

function Shell({ title, subtitle, children }: { title: string; subtitle: string; children: React.ReactNode }) {
  return (
    <div className="relative grid min-h-dvh place-items-center px-4 py-12">
      <Backdrop />
      <div className="relative w-full max-w-[26rem] space-y-8 animate-fade-up">
        <div className="text-center">
          <Logo className="text-5xl" />
        </div>
        <Card className="border border-white/10 bg-black/70 p-2 shadow-2xl shadow-black/60 backdrop-blur-xl">
          <Card.Header className="px-5 pt-5">
            <Card.Title className="text-2xl font-bold">{title}</Card.Title>
            <Card.Description>{subtitle}</Card.Description>
          </Card.Header>
          <Card.Content className="px-5 pb-5">{children}</Card.Content>
        </Card>
        <p className="text-center text-xs text-white/35">Search via Prowlarr · Streams in your browser · Never seeds</p>
      </div>
    </div>
  )
}

export function SetupPage() {
  const status = useSetupStatus()
  const setup = useSetup()
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [profileName, setProfileName] = useState('')

  // Fresh setup → straight to Prowlarr; otherwise someone already owns this server.
  if (status.data && !status.data.needsSetup) return <Navigate to={setup.isSuccess ? '/settings' : '/'} replace />

  return (
    <Shell title="Welcome to TorrFlix" subtitle="Create the admin account and your owner profile. You’ll connect Prowlarr next.">
      <Form
        className="space-y-4"
        validationBehavior="aria"
        onSubmit={(e) => {
          e.preventDefault()
          setup.mutate({ username: username.trim(), password, ...(profileName.trim() && { profileName: profileName.trim() }) })
        }}
      >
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
        <TextField name="profileName" value={profileName} onChange={setProfileName} maxLength={24}>
          <Label>Your profile name</Label>
          <Input placeholder={username.trim().slice(0, 24) || 'admin'} />
          <Description>Shown on “Who’s watching?”. You can add more profiles later.</Description>
        </TextField>
        {setup.error && <p className="text-sm text-danger" role="alert">{setup.error.message}</p>}
        <Button type="submit" fullWidth size="lg" className="font-bold" isDisabled={setup.isPending || password.length < 10 || password !== confirm}>
          {setup.isPending && <Spinner size="sm" color="current" />}
          Create account
        </Button>
      </Form>
    </Shell>
  )
}

export function LoginPage() {
  const status = useSetupStatus()
  const login = useLogin()
  const navigate = useNavigate()
  const loc = useLocation()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const from = (loc.state as { from?: string } | null)?.from ?? '/'

  if (status.data?.needsSetup) return <Navigate to="/setup" replace />
  if (status.data?.authDisabled) return <Navigate to="/" replace />

  return (
    <Shell title="Sign in" subtitle="Pick up right where you left off.">
      <Form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          login.mutate({ username: username.trim(), password }, { onSuccess: () => navigate(from, { replace: true }) })
        }}
      >
        <TextField isRequired name="username" value={username} onChange={setUsername} autoComplete="username" autoFocus>
          <Label>Username</Label>
          <Input />
        </TextField>
        <TextField isRequired name="password" type="password" value={password} onChange={setPassword} autoComplete="current-password">
          <Label>Password</Label>
          <Input />
        </TextField>
        {login.error && (
          <p className="rounded-lg bg-danger/10 px-3 py-2 text-sm text-danger" role="alert">
            {login.error.message.toLowerCase().includes('rate') ? 'Too many attempts — wait a minute and try again.' : 'Incorrect username or password.'}
          </p>
        )}
        <Button type="submit" fullWidth size="lg" className="font-bold" isDisabled={login.isPending || !username || !password}>
          {login.isPending && <Spinner size="sm" color="current" />}
          Sign in
        </Button>
      </Form>
    </Shell>
  )
}
