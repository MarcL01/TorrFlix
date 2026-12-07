import { Button, Spinner, toast } from '@heroui/react'
import { LogOut, Pencil, Plus } from 'lucide-react'
import { useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { Logo } from '@/components/Brand'
import { PinModal, ProfileAvatar, ProfileFormModal } from '@/components/Profile'
import { ErrorState } from '@/components/States'
import { useLogout, useMe, useProfiles, useSelectProfile, useSystem } from '@/data/hooks'
import type { Profile } from '@/data/types'
import { cn } from '@/lib/format'
import { Marquee } from '@/components/Marquee'

/** "Who's watching?" — shown after sign-in and from the account menu. */
export default function ProfilesPage() {
  const navigate = useNavigate()
  const loc = useLocation()
  const state = (loc.state ?? {}) as { from?: string; pick?: number }
  const { data: me } = useMe()
  const { data: sys } = useSystem()
  const profiles = useProfiles()
  const select = useSelectProfile()
  const logout = useLogout()
  const current = me?.profile ?? null
  const isOwner = current?.isOwner ?? false

  // A locked profile picked from the account menu opens its PIN prompt straight away.
  const [locked, setLocked] = useState<Profile | null>(() => null)
  const [adding, setAdding] = useState(false)
  const pickFromMenu = state.pick != null ? profiles.data?.find((p) => p.id === state.pick && p.hasPin) : undefined
  const pinFor = locked ?? pickFromMenu ?? null

  const go = (p: Profile) => {
    toast(`Watching as ${p.name}`, { timeout: 2500 })
    const from = state.from && state.from !== '/profiles' ? state.from : '/'
    // Switching profile mid-title would show someone else's resume point; start from Home.
    navigate(current && current.id !== p.id ? '/' : from, { replace: true })
  }

  const pick = (p: Profile) => {
    if (p.hasPin && p.id !== current?.id) return setLocked(p)
    select.mutate({ id: p.id }, { onSuccess: go, onError: (e) => toast('Couldn’t switch profile', { description: e.message, variant: 'danger' }) })
  }

  const closePin = (open: boolean) => {
    if (open) return
    setLocked(null)
    if (state.pick != null) navigate(loc.pathname, { replace: true, state: { from: state.from } })
  }

  return (
    <div className="relative min-h-dvh overflow-hidden">
      <div aria-hidden className="pointer-events-none absolute left-1/2 top-1/3 size-[50rem] -translate-x-1/2 -translate-y-1/2 rounded-full bg-brand/10 blur-[160px]" />
      <header className="relative mt-[env(safe-area-inset-top)] flex h-16 items-center px-[clamp(1rem,4vw,3.5rem)] lg:h-[4.25rem]">
        <Logo className="text-[1.85rem] lg:text-[2.1rem]" />
      </header>

      <main className="relative mx-auto flex min-h-[calc(100dvh-8rem)] max-w-6xl flex-col items-center justify-center gap-10 px-4 pb-16 text-center">
        <h1 className="animate-fade-up text-3xl font-bold tracking-tight sm:text-5xl">Who’s watching?</h1>

        {profiles.isLoading ? (
          <Spinner size="lg" />
        ) : profiles.error ? (
          <ErrorState error={profiles.error} onRetry={() => profiles.refetch()} />
        ) : (
          <ul className="flex max-w-6xl flex-wrap justify-center gap-x-5 gap-y-7 sm:gap-x-8 [animation-delay:80ms] animate-fade-up">
            {profiles.data?.map((p) => (
              <li key={p.id}>
                <button
                  type="button"
                  onClick={() => pick(p)}
                  disabled={select.isPending}
                  aria-label={`${p.name}${p.hasPin ? ' (locked)' : ''}${p.id === current?.id ? ' (current)' : ''}`}
                  className="group flex w-[clamp(6.5rem,22vw,10rem)] flex-col items-center gap-3 rounded-lg outline-none"
                >
                  <ProfileAvatar
                    name={p.name}
                    avatar={p.avatar}
                    locked={p.hasPin}
                    className={cn(
                      'w-full ring-offset-4 ring-offset-background transition duration-200',
                      'group-hover:ring-4 group-hover:ring-white group-focus-visible:ring-4 group-focus-visible:ring-white',
                      p.id === current?.id && 'ring-2 ring-white/60',
                      select.isPending && select.variables?.id === p.id && 'animate-pulse',
                    )}
                  />
                  <Marquee className="max-w-full text-center text-sm text-white/60 transition-colors group-hover:text-white sm:text-base">{p.name}</Marquee>
                </button>
              </li>
            ))}
            {isOwner && (profiles.data?.length ?? 0) < 8 && (
              <li>
                <button
                  type="button"
                  onClick={() => setAdding(true)}
                  className="group flex w-[clamp(6.5rem,22vw,10rem)] flex-col items-center gap-3 rounded-lg outline-none"
                >
                  <span className="grid aspect-square w-full place-items-center rounded-md border-2 border-dashed border-white/20 text-white/50 transition group-hover:border-white group-hover:bg-white/5 group-hover:text-white group-focus-visible:border-white">
                    <Plus className="size-1/3" />
                  </span>
                  <span className="text-sm text-white/60 group-hover:text-white sm:text-base">Add profile</span>
                </button>
              </li>
            )}
          </ul>
        )}

        <div className="flex flex-wrap items-center justify-center gap-3 [animation-delay:160ms] animate-fade-up">
          {isOwner && (
            <Button variant="outline" className="border-white/40 px-6 tracking-wide text-white/80 hover:text-white" onPress={() => navigate('/settings?tab=profiles')}>
              <Pencil className="size-4" /> Manage profiles
            </Button>
          )}
          {!sys?.authDisabled && (
            <Button variant="ghost" className="text-white/60" onPress={() => logout.mutate()}>
              <LogOut className="size-4" /> Sign out
            </Button>
          )}
        </div>
      </main>

      <PinModal key={pinFor?.id ?? 'none'} profile={pinFor} onOpenChange={closePin} onSelected={(p) => { setLocked(null); go(p) }} />
      {adding && <ProfileFormModal isOpen onOpenChange={setAdding} />}
    </div>
  )
}
