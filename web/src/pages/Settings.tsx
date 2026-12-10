import {
  Button,
  Checkbox,
  CheckboxGroup,
  Chip,
  Description,
  FieldError,
  Form,
  Input,
  Label,
  Spinner,
  Switch,
  Tabs,
  TextField,
  toast,
} from '@heroui/react'
import { CheckCircle2, Crown, Globe, KeyRound, Lock, LogOut, Pencil, Plus, RefreshCw, Server, ShieldCheck, ShieldAlert, Users, XCircle, Zap } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ProfileAvatar, ProfileFormModal } from '@/components/Profile'
import { SecretField } from '@/components/SecretField'
import {
  useIndexers,
  useIsOwner,
  useProfiles,
  useIndexerSelection,
  useLogout,
  useMe,
  useMetadataSettings,
  useProwlarr,
  useSaveMetadata,
  useSaveProwlarr,
  useSyncIndexers,
  useSystem,
  useTestProwlarr,
} from '@/data/hooks'
import type { Indexer, Profile, ProwlarrTestResult } from '@/data/types'
import { bytes, cn } from '@/lib/format'
import { Marquee } from '@/components/Marquee'
import { setAutoplayTrailers, useAutoplayTrailers } from '@/lib/trailer'

function Panel({ title, description, children, aside }: { title: string; description?: React.ReactNode; children: React.ReactNode; aside?: React.ReactNode }) {
  return (
    <section className="rounded-2xl bg-surface p-5 ring-1 ring-white/5 sm:p-6">
      <header className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1">
          <h2 className="text-lg font-bold">{title}</h2>
          {description && <p className="max-w-2xl text-sm leading-relaxed text-muted">{description}</p>}
        </div>
        {aside}
      </header>
      {children}
    </section>
  )
}

function ProwlarrPanel() {
  const { data: s, isLoading } = useProwlarr()
  const test = useTestProwlarr()
  const save = useSaveProwlarr()
  // null = untouched → show the saved URL from the server.
  const [urlDraft, setUrl] = useState<string | null>(null)
  const url = urlDraft ?? s?.url ?? ''
  const [apiKey, setApiKey] = useState('')
  const [saves, setSaves] = useState(0)
  const [result, setResult] = useState<ProwlarrTestResult | null>(null)

  const body = { url: url.trim().replace(/\/+$/, ''), apiKey: apiKey.trim() || undefined }
  const needsKey = !s?.apiKeySet && !apiKey.trim()

  return (
    <Panel
      title="Prowlarr connection"
      description="TorrFlix searches only through Prowlarr. Connect once — every torrent indexer configured in Prowlarr is discovered automatically."
      aside={
        isLoading ? null : s?.connected ? (
          <Chip color="success" variant="soft">
            <CheckCircle2 className="size-3.5" /> Connected{s.version ? ` · v${s.version}` : ''}
          </Chip>
        ) : (
          <Chip color="danger" variant="soft">
            <XCircle className="size-3.5" /> Not connected
          </Chip>
        )
      }
    >
      <Form
        className="grid grid-cols-1 gap-4 md:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate(body, {
            onSuccess: (r) => {
              setApiKey('')
              setSaves((n) => n + 1)
              setResult(null)
              toast('Prowlarr connected', { description: `${r.indexers.length} indexers found`, variant: 'success' })
            },
            onError: (err) => toast('Couldn’t save', { description: err.message, variant: 'danger' }),
          })
        }}
      >
        <TextField isRequired name="url" type="url" value={url} onChange={setUrl}>
          <Label>Prowlarr URL</Label>
          <Input placeholder="http://localhost:9696" />
          <Description>Reachable from the TorrFlix server, including any URL base.</Description>
          <FieldError />
        </TextField>
        <SecretField
          key={saves}
          name="apiKey"
          label="API key"
          savedLength={s?.apiKeySet ? s.apiKeyLength || 32 : 0}
          value={apiKey}
          onChange={setApiKey}
          placeholder="Prowlarr → Settings → General → API Key"
          description="Stored on the server and never sent back to the browser."
        />
        <div className="flex flex-wrap items-center gap-3 md:col-span-2">
          <Button
            variant="secondary"
            isDisabled={!url.trim() || needsKey || test.isPending}
            onPress={() => test.mutate(body, { onSuccess: setResult, onError: (e) => setResult({ ok: false, error: e.message }) })}
          >
            {test.isPending ? <Spinner size="sm" color="current" /> : <ShieldCheck className="size-4" />}
            Test connection
          </Button>
          <Button type="submit" isDisabled={!url.trim() || needsKey || save.isPending}>
            {save.isPending && <Spinner size="sm" color="current" />}
            Save & discover indexers
          </Button>
          {result && (
            <span className={cn('inline-flex items-center gap-1.5 text-sm', result.ok ? 'text-success' : 'text-danger')} role="status">
              {result.ok ? <CheckCircle2 className="size-4" /> : <XCircle className="size-4" />}
              {result.ok ? `${result.appName ?? 'Prowlarr'} v${result.version} · ${result.indexerCount ?? 0} indexers` : result.error}
            </span>
          )}
        </div>
      </Form>
    </Panel>
  )
}

function PrivacyChip({ p }: { p: Indexer['privacy'] }) {
  if (p === 'private')
    return (
      <Chip size="sm" variant="soft" color="warning">
        <Lock className="size-3" /> Private
      </Chip>
    )
  if (p === 'semiPrivate')
    return (
      <Chip size="sm" variant="soft" color="accent">
        Semi-private
      </Chip>
    )
  return (
    <Chip size="sm" variant="tertiary">
      <Globe className="size-3" /> Public
    </Chip>
  )
}

function IndexersPanel() {
  const { data: pr } = useProwlarr()
  const { data, isLoading } = useIndexers(Boolean(pr?.connected))
  const sync = useSyncIndexers()
  const selection = useIndexerSelection()
  const searchable = useMemo(() => (data ?? []).filter((i) => i.searchable), [data])
  const unavailable = useMemo(() => (data ?? []).filter((i) => !i.searchable), [data])
  const included = searchable.filter((i) => !i.excluded).map((i) => String(i.id))

  const apply = (ids: string[]) => {
    const keep = new Set(ids)
    selection.mutate(
      searchable.filter((i) => !keep.has(String(i.id))).map((i) => i.id),
      { onError: (e) => toast('Couldn’t save the indexer choice', { description: e.message, variant: 'danger' }) },
    )
  }

  if (!pr?.connected) return null
  return (
    <Panel
      title="Indexers"
      description="All indexers are searched by default. Untick any you want TorrFlix to skip — changes save instantly."
      aside={
        <div className="flex items-center gap-2">
          <span className="text-sm tabular-nums text-muted">
            {included.length} of {searchable.length} searching
          </span>
          <Button size="sm" variant="ghost" onPress={() => sync.mutate(undefined, { onError: (e) => toast('Sync failed', { description: e.message, variant: 'danger' }) })} isDisabled={sync.isPending}>
            <RefreshCw className={cn('size-4', sync.isPending && 'animate-spin')} /> Sync
          </Button>
        </div>
      }
    >
      {isLoading ? (
        <div className="grid gap-2 sm:grid-cols-2">
          {Array.from({ length: 6 }, (_, i) => (
            <div key={i} className="h-14 rounded-xl skeleton-shine" />
          ))}
        </div>
      ) : (
        <div className="space-y-4">
          <div className="flex gap-2">
            <Button size="sm" variant="tertiary" onPress={() => apply(searchable.map((i) => String(i.id)))}>
              Select all
            </Button>
            <Button size="sm" variant="tertiary" onPress={() => apply([])}>
              Select none
            </Button>
          </div>
          <CheckboxGroup aria-label="Indexers to search" value={included} onChange={apply} className="grid gap-2 sm:grid-cols-2">
            {searchable.map((i) => (
              <Checkbox
                key={i.id}
                value={String(i.id)}
                className={cn(
                  'rounded-xl border px-3.5 py-3 transition-colors',
                  included.includes(String(i.id)) ? 'border-white/15 bg-surface-secondary' : 'border-white/5 opacity-70',
                )}
              >
                <Checkbox.Content className="w-full">
                  <Checkbox.Control className="border border-white/30">
                    <Checkbox.Indicator />
                  </Checkbox.Control>
                  <Label className="min-w-0 flex-1 font-medium">
                    <Marquee>{i.name}</Marquee>
                  </Label>
                  <PrivacyChip p={i.privacy} />
                </Checkbox.Content>
              </Checkbox>
            ))}
          </CheckboxGroup>
          {unavailable.length > 0 && (
            <div className="space-y-2 pt-2">
              <p className="text-xs font-semibold uppercase tracking-wider text-muted">Not searchable</p>
              <div className="flex flex-wrap gap-2">
                {unavailable.map((i) => (
                  <Chip key={i.id} size="sm" variant="tertiary" className="opacity-60">
                    {i.name} · {!i.enabledInProwlarr ? 'disabled in Prowlarr' : i.protocol !== 'torrent' ? i.protocol : 'no search support'}
                  </Chip>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </Panel>
  )
}

function MetadataPanel() {
  const { data: s } = useMetadataSettings()
  const save = useSaveMetadata()
  const [tmdb, setTmdb] = useState('')
  const [trakt, setTrakt] = useState('')
  const [saves, setSaves] = useState(0)
  return (
    <Panel
      title="Artwork & discovery"
      description={
        <>
          Posters, backdrops and title logos come from <b className="text-foreground/90">Cinemeta</b> out of the box — no key needed. Add optional keys
          for richer art (TMDB) and Trending rows (Trakt). Search always stays Prowlarr-only.
        </>
      }
    >
      <Form
        className="grid grid-cols-1 gap-4 md:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate(
            { ...(tmdb ? { tmdbKey: tmdb } : {}), ...(trakt ? { traktClientId: trakt } : {}) },
            {
              onSuccess: () => {
                setTmdb('')
                setTrakt('')
                setSaves((n) => n + 1)
                toast('Saved', { variant: 'success' })
              },
            },
          )
        }}
      >
        <SecretField
          key={`tmdb-${saves}`}
          name="tmdb"
          label="TMDB API key"
          savedLength={s?.tmdbKeySet ? s.tmdbKeyLength || 32 : 0}
          value={tmdb}
          onChange={setTmdb}
          isRequired={false}
          placeholder="Optional · v3 API key"
          description="themoviedb.org → Settings → API"
        />
        <SecretField
          key={`trakt-${saves}`}
          name="trakt"
          label="Trakt client ID"
          savedLength={s?.traktClientIdSet ? s.traktClientIdLength || 32 : 0}
          value={trakt}
          onChange={setTrakt}
          isRequired={false}
          placeholder="Optional"
          description="trakt.tv → Settings → Your API Apps"
        />
        <div className="flex gap-3 md:col-span-2">
          <Button type="submit" isDisabled={(!tmdb && !trakt) || save.isPending}>
            Save keys
          </Button>
          {(s?.tmdbKeySet || s?.traktClientIdSet) && (
            <Button
              variant="ghost"
              onPress={() =>
                save.mutate(
                  { tmdbKey: '', traktClientId: '' },
                  {
                    onSuccess: () => setSaves((n) => n + 1),
                    onError: (e) => toast('Couldn’t clear the keys', { description: e.message, variant: 'danger' }),
                  },
                )
              }
            >
              Clear all keys
            </Button>
          )}
        </div>
      </Form>
    </Panel>
  )
}

function Row({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <div className="grid gap-1 border-b border-separator py-3.5 last:border-0 sm:grid-cols-[14rem_1fr] sm:gap-4">
      <dt className="text-sm text-muted">{k}</dt>
      <dd className="min-w-0 break-words text-sm">{children}</dd>
    </div>
  )
}

function ServerPanel() {
  const { data: s } = useSystem()
  if (!s) return <div className="h-64 rounded-2xl skeleton-shine" />
  const iface = s.torrentInterface
  return (
    <Panel
      title="Server"
      description={
        <>
          These come from <code className="rounded bg-surface-secondary px-1">torrflix.toml</code>. Edit the file and restart TorrFlix to change them.
        </>
      }
      aside={<Server className="size-5 text-muted" />}
    >
      <dl>
        <Row k="Version">{s.version}</Row>
        <Row k="Public address">
          {s.publicAddress ? (
            <code>{s.publicAddress}</code>
          ) : (
            <span className="text-warning">Not set — cast & external-player links use the address you browse from.</span>
          )}
        </Row>
        <Row k="Torrent interface (VPN)">
          {iface ? (
            <span className="inline-flex flex-wrap items-center gap-2">
              <code>{iface.name}</code>
              {iface.up ? (
                <Chip size="sm" color="success" variant="soft">
                  <ShieldCheck className="size-3" /> Up · {iface.addresses.join(', ')}
                </Chip>
              ) : (
                <Chip size="sm" color="warning" variant="soft">
                  <ShieldAlert className="size-3" /> Down — traffic paused
                </Chip>
              )}
            </span>
          ) : (
            <span className="text-muted">Not bound — torrent traffic uses the default route.</span>
          )}
        </Row>
        <Row k="Seeding">
          <span className="text-success">Never — uploads disabled, inbound peers refused, torrents leave the swarm when complete.</span>
        </Row>
        <Row k="Downloads folder">
          <code>{s.downloadsDir}</code>
        </Row>
        <Row k="Streaming cache">
          <code>{s.cacheDir}</code>
          <span className="block text-white/60">
            {bytes(s.playsCacheUsed)} used of {bytes(s.playsCacheMax)}
          </span>
        </Row>
        <Row k="ffmpeg">
          {s.ffmpeg.available ? `Available (${s.ffmpeg.version ?? 'unknown version'}) — MKV and surround audio repackaged, HEVC converted when the browser can’t decode it` : 'Not found — unsupported formats open in an external player'}
        </Row>
        {s.ffmpeg.available && (
          <Row k="Video conversion">
            {s.ffmpeg.encoder === 'h264_nvenc' ? (
              <Chip size="sm" color="success" variant="soft">
                <Zap className="size-3" /> GPU · {s.ffmpeg.gpu || 'NVIDIA'} (NVENC)
              </Chip>
            ) : (
              'CPU (libx264)'
            )}
            {s.ffmpeg.maxResolution && (
              <span className="block text-white/60">
                Up to {s.ffmpeg.maxResolution} — larger video is scaled down when it has to be converted
              </span>
            )}
            {s.ffmpeg.encoder !== 'h264_nvenc' && s.ffmpeg.noGpu && <span className="block text-white/60">No GPU encoding: {s.ffmpeg.noGpu}</span>}
          </Row>
        )}
        <Row k="Authentication">{s.authDisabled ? 'Disabled (trusted reverse proxy)' : 'Built-in admin account'}</Row>
      </dl>
    </Panel>
  )
}

function AccountPanel() {
  const { data: me } = useMe()
  const { data: s } = useSystem()
  const logout = useLogout()
  return (
    <Panel title="Account" aside={<KeyRound className="size-5 text-muted" />}>
      {s?.authDisabled ? (
        <p className="text-sm text-muted">Authentication is handled by your reverse proxy.</p>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-4">
          <p className="text-sm">
            Signed in as <b>{me?.username}</b>
          </p>
          <Button variant="danger-soft" onPress={() => logout.mutate()}>
            <LogOut className="size-4" /> Sign out
          </Button>
        </div>
      )}
    </Panel>
  )
}

function ProfilesPanel() {
  const { data: me } = useMe()
  const { data: profiles, isLoading } = useProfiles()
  const isOwner = useIsOwner()
  const [editing, setEditing] = useState<Profile | 'new' | null>(null)
  const current = me?.profile
  return (
    <Panel
      title="Profiles"
      description={
        isOwner
          ? 'Everyone gets their own Continue Watching and resume points. Downloads are shared by all profiles.'
          : 'You can change your own name, colour and PIN. Ask the owner to add or remove profiles.'
      }
      aside={
        isOwner && (profiles?.length ?? 0) < 8 ? (
          <Button size="sm" onPress={() => setEditing('new')}>
            <Plus className="size-4" /> Add profile
          </Button>
        ) : (
          <Users className="size-5 text-muted" />
        )
      }
    >
      {isLoading ? (
        <div className="space-y-2">
          {[0, 1].map((i) => (
            <div key={i} className="h-16 rounded-xl skeleton-shine" />
          ))}
        </div>
      ) : (
        <ul className="divide-y divide-white/5">
          {profiles?.map((p) => {
            const canEdit = isOwner || p.id === current?.id
            return (
              <li key={p.id} className="flex items-center gap-4 py-3">
                <ProfileAvatar name={p.name} avatar={p.avatar} className="size-12 shrink-0" />
                <div className="min-w-0 flex-1">
                  <Marquee className="font-semibold">{p.name}</Marquee>
                  <div className="mt-1 flex flex-wrap gap-1.5">
                    {p.isOwner && (
                      <Chip size="sm" variant="soft" color="accent">
                        <Crown className="size-3" /> Owner
                      </Chip>
                    )}
                    {p.id === current?.id && (
                      <Chip size="sm" variant="soft">
                        You
                      </Chip>
                    )}
                    {p.hasPin && (
                      <Chip size="sm" variant="soft">
                        <Lock className="size-3" /> PIN
                      </Chip>
                    )}
                  </div>
                </div>
                {canEdit && (
                  <Button size="sm" variant="ghost" aria-label={`Edit ${p.name}`} onPress={() => setEditing(p)}>
                    <Pencil className="size-4" /> <span className="hidden sm:inline">Edit</span>
                  </Button>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {editing && (
        <ProfileFormModal
          key={editing === 'new' ? 'new' : editing.id}
          isOpen
          onOpenChange={(o) => !o && setEditing(null)}
          profile={editing === 'new' ? undefined : editing}
          canDelete={isOwner && editing !== 'new' && !editing.isOwner}
        />
      )}
    </Panel>
  )
}

/** Choices kept in this browser only, so a TV and a phone can differ. */
function DevicePanel() {
  const trailers = useAutoplayTrailers()
  return (
    <Panel title="This device" description="Saved in this browser only, so each TV, phone and computer can choose differently.">
      <Switch isSelected={trailers} onChange={setAutoplayTrailers}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
          <Label>Autoplay trailers</Label>
        </Switch.Content>
        <Description>Play trailers muted behind the featured title and title pages, and when the mouse rests on a poster.</Description>
      </Switch>
    </Panel>
  )
}

type Tab = 'prowlarr' | 'metadata' | 'profiles' | 'server' | 'account'

const TABS: { id: Tab; label: string; ownerOnly?: boolean }[] = [
  { id: 'prowlarr', label: 'Search', ownerOnly: true },
  { id: 'metadata', label: 'Metadata', ownerOnly: true },
  { id: 'profiles', label: 'Profiles' },
  { id: 'server', label: 'Server' },
  { id: 'account', label: 'Account' },
]

export default function SettingsPage() {
  const [params, setParams] = useSearchParams()
  const isOwner = useIsOwner()
  // Only the owner profile can change server-wide settings; the server enforces this too.
  const tabs = TABS.filter((t) => isOwner || !t.ownerOnly)
  const asked = params.get('tab') as Tab | null
  const tab = asked && tabs.some((t) => t.id === asked) ? asked : tabs[0].id
  return (
    <div className="mx-auto max-w-5xl space-y-6 px-[var(--gutter)] pb-20 pt-[calc(7rem+env(safe-area-inset-top))]">
      <h1 className="text-3xl font-black tracking-tight sm:text-4xl">Settings</h1>
      <Tabs selectedKey={tab} onSelectionChange={(k) => setParams({ tab: String(k) }, { replace: true })}>
        <Tabs.ListContainer>
          <Tabs.List aria-label="Settings sections">
            {tabs.map(({ id: k, label }) => (
              <Tabs.Tab key={k} id={k} className="whitespace-nowrap">
                {label}
                <Tabs.Indicator />
              </Tabs.Tab>
            ))}
          </Tabs.List>
        </Tabs.ListContainer>
        {isOwner && (
          <>
            <Tabs.Panel id="prowlarr" className="space-y-5 pt-6">
              <ProwlarrPanel />
              <IndexersPanel />
            </Tabs.Panel>
            <Tabs.Panel id="metadata" className="pt-6">
              <MetadataPanel />
            </Tabs.Panel>
          </>
        )}
        <Tabs.Panel id="profiles" className="pt-6">
          <ProfilesPanel />
        </Tabs.Panel>
        <Tabs.Panel id="server" className="pt-6">
          <ServerPanel />
        </Tabs.Panel>
        <Tabs.Panel id="account" className="space-y-6 pt-6">
          <AccountPanel />
          <DevicePanel />
        </Tabs.Panel>
      </Tabs>
    </div>
  )
}
