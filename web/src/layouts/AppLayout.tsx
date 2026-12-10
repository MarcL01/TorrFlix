import { Button, Dropdown, Label, SearchField, Tooltip, toast } from '@heroui/react'
import { Download, Film, Home, LogOut, MonitorPlay, Pencil, Search, Settings, ShieldAlert, Tv, Unplug, Users, X } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router'
import { Logo, Monogram } from '@/components/Brand'
import { ProfileAvatar } from '@/components/Profile'
import { ProgressRing } from '@/components/DownloadButton'
import { isActive, useLogout, useMe, useProfiles, useProwlarr, useSelectProfile, useSyncReleaseStates, useSystem, useTorrents } from '@/data/hooks'
import { useLiveEvents } from '@/data/live'
import { cn } from '@/lib/format'
import { magnetHref, parseMagnet } from '@/lib/magnet'
import { titleHref } from '@/lib/media'
import { Marquee } from '@/components/Marquee'
import { isTV } from '@/lib/tv'
import { SuggestionList, suggestionText, useSuggestions } from '@/components/Suggestions'
import { TrailerPlayerHost } from '@/components/Trailer'
import type { MetaItem } from '@/data/types'

const NAV = [
  { to: '/', label: 'Home', icon: Home, end: true },
  { to: '/search?type=movie', label: 'Movies', icon: Film },
  { to: '/search?type=series', label: 'Series', icon: Tv },
  { to: '/watch-now', label: 'Watch Now', icon: MonitorPlay },
]

function useScrolled(threshold = 24) {
  const [s, setS] = useState(false)
  useEffect(() => {
    const on = () => setS(window.scrollY > threshold)
    on()
    window.addEventListener('scroll', on, { passive: true })
    return () => window.removeEventListener('scroll', on)
  }, [threshold])
  return s
}

function NavSearch() {
  const navigate = useNavigate()
  const loc = useLocation()
  const [params] = useSearchParams()
  const onSearchPage = loc.pathname === '/search'
  const [open, setOpen] = useState(onSearchPage)
  const [value, setValue] = useState(onSearchPage ? (params.get('magnet') ?? params.get('q') ?? '') : '')
  // Without Prowlarr only magnet links work.
  const canSearch = useProwlarr().data?.connected !== false
  // State resets on entering/leaving /search because the parent keys this component by it.
  const type = params.get('type')
  const [focused, setFocused] = useState(false)
  // Hidden after a pick or Escape, and for text already in the box (a search's own query), until it is edited.
  const [dismissed, setDismissed] = useState(true)
  const [active, setActive] = useState(-1)
  const items = useSuggestions(value, type === 'movie' || type === 'series' ? type : 'all', canSearch && open)
  const showList = focused && !dismissed && items.length > 0

  const go = (q: string) => {
    const m = parseMagnet(q)
    if (m) return navigate(magnetHref(m))
    const sp = new URLSearchParams()
    if (q) sp.set('q', q)
    if (type) sp.set('type', type)
    navigate(`/search?${sp}`)
  }

  // A picked title only rewrites what Prowlarr is asked; Enter alone searches the text as typed.
  const pick = (it: MetaItem) => {
    const t = suggestionText(it)
    setValue(t)
    setDismissed(true)
    setActive(-1)
    go(t)
  }
  const edit = (v: string) => {
    setValue(v)
    setDismissed(false)
    setActive(-1)
  }
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (!showList) return
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      const n = items.length
      setActive((a) => (e.key === 'ArrowDown' ? (a + 1 >= n ? -1 : a + 1) : a <= -1 ? n - 1 : a - 1))
    } else if (e.key === 'ArrowRight' && items[active]) {
      // On a chosen suggestion, Right opens its page (as its chevron does).
      e.preventDefault()
      setDismissed(true)
      navigate(titleHref(items[active]))
    } else if (e.key === 'Escape') setDismissed(true)
  }

  // On a TV the box would pop the TV's own keyboard: search has an on-screen one instead.
  if (isTV() && !onSearchPage)
    return (
      <Button isIconOnly variant="ghost" aria-label="Search" onPress={() => navigate('/search')} className="shrink-0 text-white">
        <Search className="size-5" />
      </Button>
    )
  if (isTV()) return null

  if (!open)
    return (
      <Button isIconOnly variant="ghost" aria-label="Search" onPress={() => setOpen(true)} className="shrink-0 text-white">
        <Search className="size-5" />
      </Button>
    )

  return (
    // No transform on this box (so no animation here): the phone list is position: fixed.
    <div className="relative min-w-0 max-w-72 flex-1">
      <SearchField
        aria-label={canSearch ? 'Search titles or open a magnet link' : 'Open a magnet link'}
        autoFocus
        value={value}
        // Typing only edits the box and suggests titles; Enter searches (or opens a magnet link).
        onChange={edit}
        onSubmit={(v) => (showList && items[active] ? pick(items[active]) : go(v.trim()))}
        onClear={() => edit('')}
        onKeyDown={onKeyDown}
        onFocus={() => setFocused(true)}
        onBlur={() => {
          setFocused(false)
          setActive(-1)
          if (!value && !onSearchPage) setOpen(false)
        }}
        className="w-full animate-fade-up"
      >
        <SearchField.Group className="w-full border border-white/15 bg-black/60 backdrop-blur-md">
          <SearchField.SearchIcon />
          <SearchField.Input
            className="min-w-0"
            placeholder={canSearch ? 'Titles or a magnet link' : 'Paste a magnet link'}
            role="combobox"
            aria-autocomplete="list"
            aria-expanded={showList}
            aria-controls={showList ? 'nav-suggest' : undefined}
            aria-activedescendant={showList && active >= 0 ? `nav-suggest-${active}` : undefined}
            aria-describedby={canSearch ? 'nav-suggest-hint' : undefined}
          />
          <SearchField.ClearButton />
        </SearchField.Group>
      </SearchField>
      <span id="nav-suggest-hint" hidden>
        Titles are suggested as you type: up and down arrows choose one, Enter searches for it, Right arrow opens its page.
      </span>
      {showList && (
        <div
          className={cn(
            'z-50 rounded-xl border border-white/10 bg-black/90 p-1.5 shadow-2xl shadow-black/60 backdrop-blur-xl animate-fade-up',
            // Phones: across the screen under the header; wider screens: under the box.
            'fixed inset-x-3 top-[calc(4.25rem+env(safe-area-inset-top))] sm:absolute sm:inset-x-auto sm:right-0 sm:top-full sm:mt-2 sm:w-[26rem]',
          )}
        >
          <SuggestionList id="nav-suggest" items={items} query={value} active={active} onPick={pick} onHover={setActive} />
        </div>
      )}
    </div>
  )
}

function DownloadsIndicator() {
  const { data } = useTorrents()
  const active = useMemo(() => (data ?? []).filter((t) => isActive(t.status)), [data])
  const progress = active.length ? active.reduce((a, t) => a + t.bytesCompleted, 0) / Math.max(1, active.reduce((a, t) => a + t.size, 0)) : 0
  return (
    <Tooltip delay={200}>
      <Link
        to="/downloads"
        aria-label={active.length ? `${active.length} active downloads` : 'Downloads'}
        className="relative grid size-10 shrink-0 place-items-center rounded-full text-white transition-colors hover:bg-white/10"
      >
        {active.length ? (
          <>
            <ProgressRing value={progress} size={30} stroke={2.5} className="absolute text-accent" />
            <Download className="size-4" />
            <span className="absolute -right-0.5 -top-0.5 grid min-w-4 place-items-center rounded-full bg-accent px-1 text-[10px] font-bold leading-4 text-accent-foreground">
              {active.length}
            </span>
          </>
        ) : (
          <Download className="size-5" />
        )}
      </Link>
      <Tooltip.Content>{active.length ? `${active.length} downloading` : 'No active downloads'}</Tooltip.Content>
    </Tooltip>
  )
}

function UserMenu() {
  const { data: me } = useMe()
  const { data: sys } = useSystem()
  const { data: profiles } = useProfiles()
  const logout = useLogout()
  const select = useSelectProfile()
  const navigate = useNavigate()
  const loc = useLocation()
  const current = me?.profile
  const others = (profiles ?? []).filter((p) => p.id !== current?.id)

  const switchTo = (id: number) => {
    const p = others.find((x) => x.id === id)
    if (!p) return
    // Locked profiles go through the picker's PIN prompt.
    if (p.hasPin) return navigate('/profiles', { state: { pick: p.id, from: loc.pathname + loc.search } })
    select.mutate(
      { id: p.id },
      {
        onSuccess: () => {
          toast(`Watching as ${p.name}`, { timeout: 2500 })
          navigate('/')
        },
        onError: (e) => toast('Couldn’t switch profile', { description: e.message, variant: 'danger' }),
      },
    )
  }

  return (
    <Dropdown>
      <Button isIconOnly variant="ghost" aria-label={current ? `Profile menu (${current.name})` : 'Account menu'} className="shrink-0 rounded-md p-0">
        {current ? <ProfileAvatar name={current.name} avatar={current.avatar} className="size-8" /> : <Monogram className="size-8 text-sm" />}
      </Button>
      <Dropdown.Popover placement="bottom end" className="min-w-56">
        <Dropdown.Menu
          onAction={(k) => {
            const key = String(k)
            if (key.startsWith('p:')) return switchTo(Number(key.slice(2)))
            if (key === 'profiles') navigate('/profiles', { state: { from: loc.pathname + loc.search } })
            if (key === 'manage') navigate('/settings?tab=profiles')
            if (key === 'settings') navigate('/settings')
            if (key === 'logout') logout.mutate()
          }}
        >
          <Dropdown.Item id="who" textValue="Current profile" isDisabled className="opacity-100">
            <div className="flex items-center gap-3">
              {current && <ProfileAvatar name={current.name} avatar={current.avatar} className="size-9" />}
              <div className="flex min-w-0 flex-col">
                <Marquee className="font-semibold">{current?.name ?? '…'}</Marquee>
                <span className="block truncate text-xs text-muted">
                  {current?.isOwner ? 'Owner · ' : ''}
                  {sys?.authDisabled ? 'Proxy sign-in' : (me?.username ?? '')}
                </span>
              </div>
            </div>
          </Dropdown.Item>
          {others.map((p) => (
            <Dropdown.Item key={p.id} id={`p:${p.id}`} textValue={`Switch to ${p.name}`}>
              <ProfileAvatar name={p.name} avatar={p.avatar} locked={p.hasPin} className="size-7" />
              <Label className="min-w-0">
                <Marquee>{p.name}</Marquee>
              </Label>
            </Dropdown.Item>
          ))}
          <Dropdown.Item id="profiles" textValue="Switch profile">
            <Users className="size-4" />
            <Label>{others.length ? 'All profiles' : 'Switch profile'}</Label>
          </Dropdown.Item>
          {current?.isOwner ? (
            <Dropdown.Item id="manage" textValue="Manage profiles">
              <Pencil className="size-4" />
              <Label>Manage profiles</Label>
            </Dropdown.Item>
          ) : null}
          <Dropdown.Item id="settings" textValue="Settings">
            <Settings className="size-4" />
            <Label>Settings</Label>
          </Dropdown.Item>
          {!sys?.authDisabled ? (
            <Dropdown.Item id="logout" textValue="Sign out" variant="danger">
              <LogOut className="size-4" />
              <Label>Sign out of TorrFlix</Label>
            </Dropdown.Item>
          ) : null}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  )
}

const HIDE_PROWLARR_BANNER = 'torrflix.hideProwlarrBanner'

function StatusBanners() {
  // Magnet-only users can dismiss the Prowlarr hint for good (per browser).
  const [hidePr, setHidePr] = useState(() => localStorage.getItem(HIDE_PROWLARR_BANNER) === '1')
  const { data: sys } = useSystem()
  const { data: pr } = useProwlarr()
  const isOwner = useMe().data?.profile?.isOwner ?? false
  const loc = useLocation()
  const iface = sys?.torrentInterface
  return (
    <div className="space-y-px">
      {iface && !iface.up && (
        <div role="status" className="flex items-center justify-center gap-2 bg-warning/95 px-4 py-2 text-center text-sm font-semibold text-warning-foreground">
          <ShieldAlert className="size-4 shrink-0" />
          VPN interface <code className="rounded bg-black/10 px-1">{iface.name}</code> is down — torrent traffic is paused until it returns.
        </div>
      )}
      {pr && !pr.connected && !hidePr && loc.pathname !== '/settings' && (
        <div role="status" className="relative flex items-center justify-center gap-2 bg-surface-secondary py-2 pl-4 pr-12 text-center text-sm text-foreground/90">
          <Unplug className="size-4 shrink-0 text-accent" />
          Title search needs Prowlarr. Magnet links work without it.
          {isOwner ? (
            <Link to="/settings" className="font-semibold text-accent underline-offset-4 hover:underline">
              Connect Prowlarr →
            </Link>
          ) : (
            <span className="text-foreground/60">Ask the owner to connect it.</span>
          )}
          <button
            type="button"
            aria-label="Dismiss"
            title="Don’t show this again"
            onClick={() => {
              localStorage.setItem(HIDE_PROWLARR_BANNER, '1')
              setHidePr(true)
            }}
            className="absolute right-2 top-1/2 grid size-8 -translate-y-1/2 place-items-center rounded-full text-foreground/60 transition-colors hover:bg-white/10 hover:text-foreground"
          >
            <X className="size-4" />
          </button>
        </div>
      )}
    </div>
  )
}

export function AppLayout() {
  useLiveEvents()
  useSyncReleaseStates()
  const scrolled = useScrolled()
  const loc = useLocation()
  const [params] = useSearchParams()
  const isActiveNav = (to: string) => {
    const [path, qs] = to.split('?')
    if (path !== loc.pathname) return false
    if (!qs) return path !== '/search' || !params.get('type')
    return new URLSearchParams(qs).get('type') === params.get('type')
  }

  return (
    <div className="relative min-h-dvh pb-20 sm:pb-0" style={{ ['--gutter' as string]: 'clamp(1rem, 4vw, 3.5rem)' }}>
      <header
        className={cn(
          'fixed inset-x-0 top-0 z-50 pt-[env(safe-area-inset-top)] transition-[background-color,box-shadow] duration-500',
          scrolled ? 'bg-background/95 shadow-lg shadow-black/30 backdrop-blur-md' : 'bg-gradient-to-b from-black/80 via-black/40 to-transparent',
        )}
      >
        <StatusBanners />
        <nav className="flex h-16 items-center gap-3 px-[var(--gutter)] sm:gap-6 lg:h-[4.25rem]" aria-label="Main">
          <Link to="/" aria-label="TorrFlix home" className="shrink-0">
            {/* Phones get the compact mark so search + actions always fit. */}
            <span className="hidden sm:block">
              <Logo className="text-[1.85rem] lg:text-[2.1rem]" />
            </span>
            <span className="block sm:hidden">
              <Logo compact className="text-[2.1rem]" />
            </span>
          </Link>
          <ul className="hidden shrink-0 items-center gap-5 md:flex">
            {NAV.map((n) => (
              <li key={n.to}>
                <NavLink
                  to={n.to}
                  className={cn(
                    'text-sm transition-colors hover:text-white/70',
                    isActiveNav(n.to) ? 'font-bold text-white' : 'font-medium text-white/80',
                  )}
                >
                  {n.label}
                </NavLink>
              </li>
            ))}
          </ul>
          <div className="ml-auto flex min-w-0 flex-1 items-center justify-end gap-1.5 sm:gap-2.5">
            <NavSearch key={loc.pathname === '/search' ? 'search' : 'browse'} />
            <DownloadsIndicator />
            <UserMenu />
          </div>
        </nav>
      </header>

      <main>
        <Outlet />
      </main>
      <TrailerPlayerHost />

      {/* Mobile tab bar */}
      <nav
        aria-label="Tabs"
        className="fixed inset-x-0 bottom-0 z-50 grid grid-cols-4 border-t border-white/10 bg-background/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-md sm:hidden"
      >
        {[
          { to: '/', label: 'Home', icon: Home },
          { to: '/search', label: 'Search', icon: Search },
          { to: '/watch-now', label: 'Watch Now', icon: MonitorPlay },
          { to: '/settings', label: 'Settings', icon: Settings },
        ].map((t) => (
          <NavLink
            key={t.to}
            to={t.to}
            end={t.to === '/'}
            className={({ isActive }) =>
              cn('flex flex-col items-center gap-1 py-2.5 text-[11px] font-medium', isActive ? 'text-white' : 'text-white/55')
            }
          >
            <t.icon className="size-5" />
            {t.label}
          </NavLink>
        ))}
      </nav>
    </div>
  )
}
