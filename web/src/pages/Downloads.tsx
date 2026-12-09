import { Button, buttonVariants, Checkbox, CheckboxGroup, Chip, Label, Modal, ProgressBar, Tabs, Tooltip, toast } from '@heroui/react'
import {
  Check,
  Copy,
  Download,
  DownloadCloud,
  FileArchive,
  FileText,
  FileVideo,
  FolderOpen,
  HardDrive,
  HardDriveDownload,
  MonitorDown,
  Pause,
  Play,
  Trash2,
  Users,
  Zap,
} from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { Artwork } from '@/components/Artwork'
import { MagnetBox } from '@/components/Magnet'
import { Marquee } from '@/components/Marquee'
import { EmptyState, ErrorState } from '@/components/States'
import {
  isActive,
  useAddTorrent,
  useDeleteKept,
  useDeleteTorrent,
  useDownloadLink,
  useIsOwner,
  useKept,
  usePauseTorrent,
  usePromoteTorrent,
  useResumeTorrent,
  useSelectFiles,
  useSystem,
  useTorrents,
} from '@/data/hooks'
import type { KeptDownload, Torrent, TorrentFile, TorrentStatus } from '@/data/types'
import { ago, bytes, cn, eta, pct, speed } from '@/lib/format'

const STATUS: Record<TorrentStatus, { label: string; color: 'default' | 'accent' | 'success' | 'warning' | 'danger' }> = {
  resolving: { label: 'Resolving', color: 'default' },
  fetching_metadata: { label: 'Fetching metadata', color: 'default' },
  queued: { label: 'Queued', color: 'default' },
  downloading: { label: 'Downloading', color: 'accent' },
  paused: { label: 'Paused', color: 'default' },
  waiting_interface: { label: 'Waiting for VPN', color: 'warning' },
  completed: { label: 'Completed', color: 'success' },
  error: { label: 'Error', color: 'danger' },
  removed: { label: 'Removed', color: 'default' },
}

/** Saves a file (or a zip of every finished file) to this device; the server sends it as an attachment. */
const fileHref = (t: Torrent, f: TorrentFile) => `/stream/${t.id}/${f.index}/${encodeURIComponent(f.name)}?download=1`
const zipHref = (t: Torrent) => `/stream/${t.id}/zip/${encodeURIComponent(t.name)}.zip`
const isDone = (f: TorrentFile) => f.selected && f.bytesCompleted >= f.size

/**
 * An iPhone/iPad home-screen app downloads a file invisibly, then shows it in
 * a full-screen viewer with no way back. There, saving goes through Safari
 * instead (progress, then Files › Downloads), using a signed link because
 * Safari doesn't share the app's login.
 */
const inHomeScreenApp = () => (navigator as Navigator & { standalone?: boolean }).standalone === true

function useSaveToDevice(t: Torrent) {
  const [target, setTarget] = useState<{ file?: TorrentFile } | null>(null)
  const save = (file?: TorrentFile) => {
    if (!inHomeScreenApp()) return window.location.assign(file ? fileHref(t, file) : zipHref(t))
    setTarget({ file })
  }
  const sheet = target && <SafariSaveSheet t={t} file={target.file} onClose={() => setTarget(null)} />
  return { save, sheet }
}

function SafariSaveSheet({ t, file, onClose }: { t: Torrent; file?: TorrentFile; onClose: () => void }) {
  const link = useDownloadLink(t.id, file?.index, true)
  const name = file ? file.name : `${t.name}.zip`
  const size = file ? file.size : t.files.filter(isDone).reduce((a, f) => a + f.size, 0)
  const copy = async () => {
    if (!link.data) return
    try {
      await navigator.clipboard.writeText(link.data)
      toast('Link copied', { description: 'Paste it into Safari to download. It works for 12 hours.', variant: 'success' })
    } catch {
      toast('Couldn’t copy the link', { variant: 'danger' })
    }
  }
  return (
    <Modal.Backdrop isOpen onOpenChange={(o) => !o && onClose()}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-md">
          <Modal.CloseTrigger />
          <Modal.Header className="pr-10">
            <Modal.Icon className="bg-accent-soft text-accent-soft-foreground">
              <MonitorDown className="size-5" />
            </Modal.Icon>
            <Modal.Heading>Save to this device</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="space-y-3">
            <p className="break-all text-sm font-medium">
              {name} <span className="font-normal text-muted">· {bytes(size)}</span>
            </p>
            <p className="text-sm text-muted">
              The home-screen app can’t show downloads, so this one goes through Safari: it shows the progress and saves the file to Files › Downloads.
            </p>
            {link.error && <p className="text-sm text-danger">{link.error.message}</p>}
          </Modal.Body>
          <Modal.Footer className="flex-wrap">
            <Button variant="secondary" isDisabled={!link.data} onPress={copy}>
              <Copy className="size-4" /> Copy link
            </Button>
            <a
              href={link.data}
              target="_blank"
              rel="noopener noreferrer"
              aria-disabled={!link.data}
              onClick={(e) => (link.data ? onClose() : e.preventDefault())}
              className={cn(buttonVariants({ variant: 'primary' }), !link.data && 'pointer-events-none opacity-50')}
            >
              <Download className="size-4" /> Download with Safari
            </a>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function SaveButton({ t }: { t: Torrent }) {
  const { save, sheet } = useSaveToDevice(t)
  const done = t.files.filter(isDone)
  if (t.status !== 'completed' || done.length === 0) return null
  const one = done.length === 1 ? done[0] : undefined
  return (
    <>
      <Tooltip delay={300}>
        <Button
          isIconOnly
          size="sm"
          variant="secondary"
          aria-label={one ? `Save ${one.name} to this device` : 'Save all files to this device as a zip'}
          onPress={() => save(one)}
        >
          <MonitorDown className="size-4" />
        </Button>
        <Tooltip.Content>{one ? 'Save to this device' : `Save all ${done.length} files to this device (.zip)`}</Tooltip.Content>
      </Tooltip>
      {sheet}
    </>
  )
}

function FilesDialog({ t, isOpen, onOpenChange }: { t: Torrent; isOpen: boolean; onOpenChange: (o: boolean) => void }) {
  const select = useSelectFiles()
  const navigate = useNavigate()
  const { save, sheet } = useSaveToDevice(t)
  const saved = t.files.filter((f) => f.selected).map((f) => String(f.index))
  // Mounted only while open (see TorrentRow), so this initializes fresh each time.
  const [sel, setSel] = useState<string[]>(saved)
  const dirty = sel.slice().sort().join() !== saved.slice().sort().join()
  const files = useMemo(() => t.files.slice().sort((a, b) => a.path.localeCompare(b.path, undefined, { numeric: true })), [t.files])
  const done = t.files.filter(isDone)
  // Picking files only matters while there's something left to fetch, or something was skipped.
  const choosing = t.mode === 'download' && (t.status !== 'completed' || saved.length < t.files.length)

  const row = (f: TorrentFile) => {
    const finished = isDone(f)
    // Folder inside the torrent, without the torrent's own top-level folder.
    const rel = f.path.startsWith(`${t.name}/`) ? f.path.slice(t.name.length + 1) : f.path
    const dir = rel.includes('/') ? rel.slice(0, rel.lastIndexOf('/')) : ''
    return (
      <div className="flex items-center gap-3 px-3 py-2.5">
        {f.isVideo ? <FileVideo className="size-4 shrink-0 text-accent" /> : <FileText className="size-4 shrink-0 text-muted" />}
        <div className="min-w-0 flex-1 space-y-1">
          <Marquee className="text-sm">{f.name}</Marquee>
          {dir && <Marquee className="text-xs text-muted">{dir}</Marquee>}
          {!f.selected ? (
            <p className="text-xs text-muted">Skipped · {bytes(f.size)}</p>
          ) : finished ? (
            <p className="text-xs tabular-nums text-muted">{bytes(f.size)}</p>
          ) : (
            <div className="flex items-center gap-2">
              <div className="h-1 flex-1 overflow-hidden rounded-full bg-white/10">
                <div className="h-full bg-accent" style={{ width: pct(f.bytesCompleted / Math.max(1, f.size)) }} />
              </div>
              <span className="shrink-0 text-xs tabular-nums text-muted">
                {pct(f.bytesCompleted / Math.max(1, f.size))} of {bytes(f.size)}
              </span>
            </div>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {f.isVideo && (
            <Button isIconOnly size="sm" variant="ghost" aria-label={`Play ${f.name}`} onPress={() => navigate(`/watch/${t.id}/${f.index}`)}>
              <Play className="size-4 fill-current" />
            </Button>
          )}
          {finished && (
            <Button isIconOnly size="sm" variant="ghost" aria-label={`Save ${f.name} to this device`} onPress={() => save(f)}>
              <MonitorDown className="size-4" />
            </Button>
          )}
        </div>
      </div>
    )
  }

  return (
    <Modal.Backdrop isOpen={isOpen} onOpenChange={onOpenChange}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-2xl">
          <Modal.CloseTrigger />
          <Modal.Header className="pr-10">
            <Modal.Heading>Files</Modal.Heading>
            <p className="line-clamp-2 break-all text-sm text-muted">{t.name}</p>
            <p className="text-xs text-muted">
              {t.files.length} file{t.files.length === 1 ? '' : 's'} · {bytes(t.size)}
              {done.length > 0 && done.length < t.files.length && ` · ${done.length} ready to save`}
            </p>
          </Modal.Header>
          <Modal.Body className="max-h-[60vh] space-y-3 overflow-y-auto">
            {choosing && (
              <p className="rounded-lg bg-surface-secondary px-3 py-2 text-xs leading-relaxed text-muted">
                Ticked files are downloaded to the server. Untick any you don’t need, like samples or extras; files already downloaded stay on disk.
              </p>
            )}
            {t.mode === 'play' && (
              <p className="rounded-lg bg-surface-secondary px-3 py-2 text-xs leading-relaxed text-muted">
                Streaming only fetches the file you’re watching. Use <b>Keep</b> to download the rest.
              </p>
            )}
            {choosing ? (
              <CheckboxGroup aria-label="Files to download to the server" value={sel} onChange={setSel} className="gap-0 divide-y divide-white/5 overflow-hidden rounded-xl ring-1 ring-white/5">
                {files.map((f) => (
                  <div key={f.index} className="flex items-center pl-3 hover:bg-white/5">
                    <Checkbox value={String(f.index)} aria-label={`Download ${f.name} to the server`}>
                      <Checkbox.Control className="border border-white/30">
                        <Checkbox.Indicator />
                      </Checkbox.Control>
                    </Checkbox>
                    <div className="min-w-0 flex-1">{row(f)}</div>
                  </div>
                ))}
              </CheckboxGroup>
            ) : (
              <ul className="divide-y divide-white/5 overflow-hidden rounded-xl ring-1 ring-white/5">
                {files.map((f) => (
                  <li key={f.index} className="hover:bg-white/5">
                    {row(f)}
                  </li>
                ))}
              </ul>
            )}
          </Modal.Body>
          <Modal.Footer className="flex-wrap">
            {done.length > 1 && (
              <Button variant="secondary" className="mr-auto" onPress={() => save()}>
                <FileArchive className="size-4" />
                Save all as .zip
              </Button>
            )}
            <Button variant="secondary" slot="close">
              Close
            </Button>
            {choosing && dirty && (
              <Button
                isDisabled={select.isPending || sel.length === 0}
                onPress={() =>
                  select.mutate(
                    { id: t.id, selected: sel.map(Number) },
                    { onSuccess: () => onOpenChange(false), onError: (e) => toast('Couldn’t change the files', { description: e.message, variant: 'danger' }) },
                  )
                }
              >
                Apply
              </Button>
            )}
          </Modal.Footer>
          {sheet}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function DeleteModal({ t, isOpen, onOpenChange }: { t: Torrent; isOpen: boolean; onOpenChange: (o: boolean) => void }) {
  const del = useDeleteTorrent()
  const cached = t.mode === 'play'
  // A kept download's files stay unless asked; the streaming cache always goes.
  const [withFiles, setWithFiles] = useState(cached)
  return (
    <Modal.Backdrop isOpen={isOpen} onOpenChange={onOpenChange}>
      <Modal.Container>
        <Modal.Dialog className="sm:max-w-md">
          <Modal.Header>
            <Modal.Icon className="bg-danger-soft text-danger-soft-foreground">
              <Trash2 className="size-5" />
            </Modal.Icon>
            <Modal.Heading>Remove {cached ? 'from the streaming cache' : 'download'}?</Modal.Heading>
          </Modal.Header>
          <Modal.Body className="space-y-4">
            <p className="break-all text-sm text-muted">{t.name}</p>
            {cached ? (
              <p className="text-sm text-muted">Its {bytes(t.bytesCompleted)} of cached data is deleted too.</p>
            ) : (
              <>
                <Checkbox isSelected={withFiles} onChange={setWithFiles}>
                  <Checkbox.Content>
                    <Checkbox.Control className="border border-white/30">
                      <Checkbox.Indicator />
                    </Checkbox.Control>
                    <Label>Also delete {bytes(t.bytesCompleted)} of files from disk</Label>
                  </Checkbox.Content>
                </Checkbox>
                {!withFiles && (
                  <p className="text-xs text-muted">
                    The files stay on disk and are listed under <b className="text-foreground/85">Kept on disk</b>, where you can delete them later.
                  </p>
                )}
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" slot="close">
              Cancel
            </Button>
            <Button
              variant="danger"
              isDisabled={del.isPending}
              onPress={() =>
                del.mutate(
                  { id: t.id, deleteFiles: cached || withFiles },
                  { onSuccess: () => onOpenChange(false), onError: (e) => toast('Couldn’t remove it', { description: e.message, variant: 'danger' }) },
                )
              }
            >
              Remove
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  )
}

function KeptRow({ k }: { k: KeptDownload }) {
  const del = useDeleteKept()
  const canRemove = useIsOwner()
  const [open, setOpen] = useState(false)
  const go = (deleteFiles: boolean) =>
    del.mutate(
      { id: k.id, deleteFiles },
      {
        onSuccess: () => {
          setOpen(false)
          if (deleteFiles) toast('Files deleted', { description: `${bytes(k.size)} freed`, variant: 'success' })
        },
        onError: (e) => toast('Couldn’t delete the files', { description: e.message, variant: 'danger' }),
      },
    )
  return (
    <li className="grid grid-cols-[4rem_1fr] gap-4 rounded-2xl bg-surface p-3 ring-1 ring-white/5 sm:grid-cols-[5.5rem_1fr_auto] sm:items-center sm:p-4">
      <Artwork src={k.poster} alt={k.name} className="row-span-2 aspect-[2/3] w-full rounded-lg sm:row-span-1" />
      <div className="min-w-0 space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" variant="soft" className="font-semibold">
            <HardDrive className="size-3" /> Kept on disk
          </Chip>
          <span className="text-xs text-muted">Removed {ago(k.keptAt)}</span>
        </div>
        <Marquee className="font-mono text-[13px] leading-snug text-foreground/90">{k.name}</Marquee>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs tabular-nums text-muted">
          <span className="font-semibold text-foreground/85">{bytes(k.size)}</span>
          <span>
            {k.files} file{k.files === 1 ? '' : 's'}
          </span>
          <code className="truncate rounded bg-white/5 px-1.5 py-0.5">{k.folder}</code>
        </div>
      </div>
      {canRemove && (
        <div className="col-start-2 flex items-center gap-1.5 sm:col-start-3 sm:justify-end">
          <Button size="sm" variant="danger-soft" onPress={() => setOpen(true)}>
            <Trash2 className="size-4" /> Delete files
          </Button>
        </div>
      )}
      {canRemove && (
        <Modal.Backdrop isOpen={open} onOpenChange={setOpen}>
          <Modal.Container>
            <Modal.Dialog className="sm:max-w-md">
              <Modal.Header>
                <Modal.Icon className="bg-danger-soft text-danger-soft-foreground">
                  <Trash2 className="size-5" />
                </Modal.Icon>
                <Modal.Heading>Delete kept files?</Modal.Heading>
              </Modal.Header>
              <Modal.Body className="space-y-3">
                <p className="break-all text-sm text-muted">{k.name}</p>
                <p className="text-sm text-muted">
                  Deletes its {k.files} file{k.files === 1 ? '' : 's'} ({bytes(k.size)}) from <code className="break-all text-xs">{k.folder}</code>. Nothing else in
                  that folder is touched.
                </p>
              </Modal.Body>
              <Modal.Footer className="flex-wrap">
                <Button variant="secondary" slot="close">
                  Cancel
                </Button>
                <Tooltip delay={300}>
                  <Button variant="secondary" isDisabled={del.isPending} onPress={() => go(false)}>
                    Keep, stop listing
                  </Button>
                  <Tooltip.Content>Leave the files where they are and remove them from this list</Tooltip.Content>
                </Tooltip>
                <Button variant="danger" isDisabled={del.isPending} onPress={() => go(true)}>
                  Delete {bytes(k.size)}
                </Button>
              </Modal.Footer>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )}
    </li>
  )
}

function TorrentRow({ t, highlight }: { t: Torrent; highlight: boolean }) {
  const navigate = useNavigate()
  const pause = usePauseTorrent()
  const resume = useResumeTorrent()
  const promote = usePromoteTorrent()
  const [files, setFiles] = useState(false)
  const [del, setDel] = useState(false)
  const canRemove = useIsOwner() // only the owner profile can delete from the shared library
  const st = STATUS[t.status]
  const video = t.files.find((f) => f.isVideo)
  const moving = isActive(t.status)
  const canPause = moving
  const canResume = t.status === 'paused' || t.status === 'error'
  const failed = (what: string) => ({ onError: (e: Error) => toast(`Couldn’t ${what}`, { description: e.message, variant: 'danger' }) })

  return (
    <li
      id={`t${t.id}`}
      className={cn(
        'grid scroll-mt-28 grid-cols-[4rem_1fr] gap-4 rounded-2xl bg-surface p-3 ring-1 ring-white/5 transition-shadow sm:grid-cols-[5.5rem_1fr_auto] sm:items-center sm:p-4',
        highlight && 'ring-2 ring-accent/70',
      )}
    >
      <Link to={t.imdbId && t.metaType ? `/title/${t.metaType}/${t.imdbId}` : '#'} className="row-span-2 sm:row-span-1">
        <Artwork src={t.poster} alt={t.name} className="aspect-[2/3] w-full rounded-lg" />
      </Link>
      <div className="min-w-0 space-y-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" color={st.color} variant="soft" className="font-semibold">
            {t.status === 'completed' && <Check className="size-3" strokeWidth={3} />}
            {st.label}
          </Chip>
          {t.mode === 'play' && (
            <Chip size="sm" variant="tertiary">
              Streaming cache
            </Chip>
          )}
          <span className="text-xs text-muted">Added {ago(t.addedAt)}</span>
        </div>
        <Marquee className="font-mono text-[13px] leading-snug text-foreground/90">{t.name}</Marquee>
        <ProgressBar aria-label="Progress" value={t.progress * 100} size="sm" color={t.status === 'completed' ? 'success' : t.status === 'error' ? 'danger' : 'accent'}>
          <ProgressBar.Track>
            <ProgressBar.Fill />
          </ProgressBar.Track>
        </ProgressBar>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs tabular-nums text-muted">
          <span className="font-semibold text-foreground/85">{pct(t.progress)}</span>
          <span>
            {bytes(t.bytesCompleted)} / {bytes(t.size)}
          </span>
          {moving && (
            <>
              <span className="inline-flex items-center gap-1">
                <Zap className="size-3" /> {speed(t.downRate)}
              </span>
              <span className="inline-flex items-center gap-1">
                <Users className="size-3" /> {t.peers}
              </span>
              <span>ETA {eta(t.eta)}</span>
            </>
          )}
          {t.error && <span className="text-danger">{t.error}</span>}
        </div>
      </div>
      <div className="col-start-2 flex flex-wrap items-center gap-1.5 sm:col-start-3 sm:justify-end">
        {video && (
          <Button size="sm" className="bg-white font-bold text-black hover:bg-white/85" onPress={() => navigate(`/watch/${t.id}/${video.index}`)}>
            <Play className="size-4 fill-current" /> Play
          </Button>
        )}
        {t.mode === 'play' && (
          <Tooltip delay={300}>
            <Button size="sm" variant="secondary" onPress={() => promote.mutate(t.id, failed('keep it'))} isDisabled={promote.isPending}>
              <HardDriveDownload className="size-4" /> Keep
            </Button>
            <Tooltip.Content>Keep as a permanent download</Tooltip.Content>
          </Tooltip>
        )}
        {canPause && (
          <Button isIconOnly size="sm" variant="secondary" aria-label="Pause" onPress={() => pause.mutate(t.id, failed('pause it'))} isDisabled={pause.isPending}>
            <Pause className="size-4" />
          </Button>
        )}
        {canResume && (
          <Button isIconOnly size="sm" variant="secondary" aria-label="Resume" onPress={() => resume.mutate(t.id, failed('resume it'))} isDisabled={resume.isPending}>
            <Play className="size-4" />
          </Button>
        )}
        <SaveButton t={t} />
        <Button isIconOnly size="sm" variant="secondary" aria-label="Files" onPress={() => setFiles(true)}>
          <FolderOpen className="size-4" />
        </Button>
        {canRemove && (
          <Button isIconOnly size="sm" variant="danger-soft" aria-label="Remove" onPress={() => setDel(true)}>
            <Trash2 className="size-4" />
          </Button>
        )}
      </div>
      {files && <FilesDialog t={t} isOpen onOpenChange={setFiles} />}
      {canRemove && <DeleteModal t={t} isOpen={del} onOpenChange={setDel} />}
    </li>
  )
}

type Tab = 'active' | 'completed' | 'cache' | 'kept'

export default function DownloadsPage() {
  const { data, isLoading, error, refetch } = useTorrents()
  const { data: sys } = useSystem()
  const { data: kept } = useKept()
  const loc = useLocation()
  const navigate = useNavigate()
  const add = useAddTorrent()
  const highlight = loc.hash.startsWith('#t') ? Number(loc.hash.slice(2)) : undefined
  const groups = useMemo(() => {
    const all = data ?? []
    return {
      active: all.filter((t) => t.mode === 'download' && t.status !== 'completed'),
      completed: all.filter((t) => t.mode === 'download' && t.status === 'completed'),
      cache: all.filter((t) => t.mode === 'play'),
    }
  }, [data])
  const hl = highlight != null ? data?.find((t) => t.id === highlight) : undefined
  // Deep links (#t42 from a Download button) open the tab that torrent lives in
  // until the user picks a tab themselves.
  const [picked, setTab] = useState<Tab | null>(null)
  const tab: Tab = picked ?? (hl ? (hl.mode === 'play' ? 'cache' : hl.status === 'completed' ? 'completed' : 'active') : 'active')
  // Once per highlight and tab (the list updates every second while anything downloads).
  const scrolledTo = useRef<string | null>(null)
  useEffect(() => {
    const key = `${highlight}:${tab}`
    if (highlight == null || scrolledTo.current === key) return
    const el = document.getElementById(`t${highlight}`)
    if (!el) return // not loaded yet, or on another tab
    scrolledTo.current = key
    requestAnimationFrame(() => el.scrollIntoView({ behavior: 'smooth', block: 'center' }))
  }, [highlight, tab, data])

  const totalRate = (data ?? []).reduce((a, t) => a + (isActive(t.status) ? t.downRate : 0), 0)
  const list = tab === 'kept' ? [] : groups[tab]
  const tabs = (
    [
      ['active', 'In progress', 'Active', groups.active.length],
      ['completed', 'Completed', 'Done', groups.completed.length],
      ['cache', 'Streaming cache', 'Cache', groups.cache.length],
      ['kept', 'Kept on disk', 'Kept', kept?.length ?? 0],
    ] as const
  ).filter(([k, , , n]) => k !== 'kept' || n > 0 || tab === 'kept')

  return (
    <div className="mx-auto max-w-6xl space-y-6 px-[var(--gutter)] pb-20 pt-[calc(7rem+env(safe-area-inset-top))]">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-3xl font-black tracking-tight sm:text-4xl">My Downloads</h1>
          <p className="text-sm text-muted">
            {totalRate ? (
              <>
                <Zap className="mr-1 inline size-3.5 text-accent" />
                {speed(totalRate)} total ·{' '}
              </>
            ) : null}
            Saved to <code className="rounded bg-surface px-1.5 py-0.5 text-xs">{sys?.downloadsDir ?? '…'}</code>
          </p>
        </div>
        {sys && (
          <div className="w-64 space-y-1.5">
            <div className="flex justify-between text-xs text-muted">
              <span>Streaming cache</span>
              <span className="tabular-nums">
                {bytes(sys.playsCacheUsed)} / {bytes(sys.playsCacheMax)}
              </span>
            </div>
            <div className="h-1.5 overflow-hidden rounded-full bg-white/10">
              <div className="h-full rounded-full bg-white/60" style={{ width: pct(sys.playsCacheUsed / Math.max(1, sys.playsCacheMax)) }} />
            </div>
          </div>
        )}
      </div>

      <section aria-label="Add a magnet link" className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-2xl bg-surface p-4 ring-1 ring-white/5">
        <p className="text-sm font-semibold">Add a magnet link</p>
        <MagnetBox
          className="max-w-none flex-1 basis-80"
          label="Download"
          icon={Download}
          isPending={add.isPending}
          onMagnet={(m, reset) =>
            add.mutate(
              { magnet: m.magnet, mode: 'download', ...(m.name && { title: m.name }) },
              {
                onSuccess: (t) => {
                  reset()
                  setTab(null)
                  navigate({ hash: `t${t.id}` }, { replace: true })
                  toast('Download started', { description: t.name || m.name || 'Fetching the file list from peers…', variant: 'success' })
                },
                onError: (e) => toast('Couldn’t add the magnet link', { description: e.message, variant: 'danger' }),
              },
            )
          }
        />
      </section>

      <Tabs selectedKey={tab} onSelectionChange={(k) => setTab(k as Tab)}>
        <Tabs.ListContainer>
          <Tabs.List aria-label="Download groups">
            {tabs.map(([k, label, short, n]) => (
              <Tabs.Tab key={k} id={k}>
                <span className="hidden sm:inline">{label}</span>
                <span className="sm:hidden">{short}</span>
                <span className="ml-1.5 rounded-full bg-white/10 px-1.5 text-[11px] tabular-nums">{n}</span>
                <Tabs.Indicator />
              </Tabs.Tab>
            ))}
          </Tabs.List>
        </Tabs.ListContainer>
      </Tabs>

      {tab === 'kept' ? (
        kept?.length ? (
          <div className="space-y-3">
            <p className="text-sm text-muted">Removed downloads whose files you kept. They still take space; delete them here when you no longer need them.</p>
            <ul className="space-y-3">
              {kept.map((k) => (
                <KeptRow key={k.id} k={k} />
              ))}
            </ul>
          </div>
        ) : (
          <EmptyState icon={HardDrive} title="Nothing kept on disk">
            Downloads you remove without deleting their files show up here.
          </EmptyState>
        )
      ) : isLoading ? (
        <div className="space-y-3">
          {[0, 1, 2].map((i) => (
            <div key={i} className="h-36 rounded-2xl skeleton-shine" />
          ))}
        </div>
      ) : error ? (
        <ErrorState error={error} onRetry={() => refetch()} />
      ) : list.length === 0 ? (
        <EmptyState
          icon={DownloadCloud}
          title={tab === 'active' ? 'Nothing downloading' : tab === 'completed' ? 'No completed downloads yet' : 'Streaming cache is empty'}
          action={
            <Link to="/search" className="text-sm font-semibold text-accent hover:underline">
              Find something to watch →
            </Link>
          }
        >
          {tab === 'cache'
            ? 'Titles you stream without downloading are cached here and evicted automatically when the cache fills up.'
            : 'Hit Download on any source and it shows up here with live progress.'}
        </EmptyState>
      ) : (
        <ul className="space-y-3">
          {list.map((t) => (
            <TorrentRow key={t.id} t={t} highlight={t.id === highlight} />
          ))}
        </ul>
      )}
    </div>
  )
}
