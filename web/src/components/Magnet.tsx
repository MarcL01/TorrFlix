import { Button, Form, Input, Spinner, TextField, toast } from '@heroui/react'
import { CircleAlert, Download, FileVideo, Magnet, Play, ShieldAlert } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useAddTorrent, usePromoteTorrent, useTorrentFiles } from '@/data/hooks'
import type { TorrentFile } from '@/data/types'
import { bytes, cn } from '@/lib/format'
import { magnetHref, parseMagnet, type ParsedMagnet } from '@/lib/magnet'

/**
 * A standalone "paste a magnet link" field. By default it opens the magnet page;
 * pass onMagnet to do something else (call reset() to clear the field after).
 */
export function MagnetBox({
  className,
  onMagnet,
  label = 'Open',
  icon: Icon = Magnet,
  isPending,
}: {
  className?: string
  onMagnet?: (m: ParsedMagnet, reset: () => void) => void
  label?: string
  icon?: React.ComponentType<{ className?: string }>
  isPending?: boolean
}) {
  const navigate = useNavigate()
  const [value, setValue] = useState('')
  const [invalid, setInvalid] = useState(false)
  return (
    <Form
      className={cn('flex w-full max-w-md items-start gap-2', className)}
      onSubmit={(e) => {
        e.preventDefault()
        const m = parseMagnet(value)
        if (!m) return setInvalid(true)
        if (onMagnet) onMagnet(m, () => setValue(''))
        else navigate(magnetHref(m))
      }}
    >
      <TextField
        aria-label="Magnet link"
        className="min-w-0 flex-1"
        value={value}
        onChange={(v) => {
          setValue(v)
          setInvalid(false)
        }}
        isInvalid={invalid}
      >
        <Input placeholder="magnet:?xt=urn:btih:…" className="font-mono text-sm" spellCheck={false} />
        {invalid && <span className="mt-1 block text-left text-xs text-danger">That isn’t a magnet link or info hash.</span>}
      </TextField>
      <Button type="submit" variant="secondary" isDisabled={!value.trim() || isPending}>
        {isPending ? <Spinner size="sm" color="current" /> : <Icon className="size-4" />}
        {label}
      </Button>
    </Form>
  )
}

const byPath = (a: TorrentFile, b: TorrentFile) => a.path.localeCompare(b.path, undefined, { numeric: true })

/** Opens a magnet link: fetches its file list from peers, then play any video or download it all. */
export function MagnetPanel({ m }: { m: ParsedMagnet }) {
  const navigate = useNavigate()
  const add = useAddTorrent()
  const promote = usePromoteTorrent()
  const [id, setId] = useState<number>()
  const [mode, setMode] = useState<'play' | 'download'>()
  const { data: t } = useTorrentFiles(id)

  const videos = useMemo(() => (t?.files ?? []).filter((f) => f.isVideo).sort(byPath), [t?.files])
  const others = (t?.files.length ?? 0) - videos.length
  const watch = (f: TorrentFile) => t && navigate(`/watch/${t.id}/${f.index}`)

  // One video and you asked to play: go straight to it.
  const single = mode === 'play' && videos.length === 1 ? videos[0] : undefined
  useEffect(() => {
    if (single && t) navigate(`/watch/${t.id}/${single.index}`, { replace: true })
  }, [single, t, navigate])

  const start = (m2: 'play' | 'download') =>
    add.mutate(
      { magnet: m.magnet, mode: m2, ...(m.name && { title: m.name }) },
      {
        onSuccess: (res) => {
          setId(res.id)
          setMode(m2)
          if (m2 === 'download') toast('Download started', { description: res.name || m.name, variant: 'success' })
        },
        onError: (e) => toast('Couldn’t open the magnet link', { description: e.message, variant: 'danger' }),
      },
    )

  const name = t?.name || m.name || 'Magnet link'
  const downloading = t?.mode === 'download'

  return (
    <article className="overflow-hidden rounded-2xl bg-surface ring-1 ring-white/5 animate-fade-up">
      <header className="flex items-start gap-4 p-5">
        <span className="grid size-12 shrink-0 place-items-center rounded-xl bg-brand/15 ring-1 ring-brand/30">
          <Magnet className="size-6 text-brand-bright" />
        </span>
        <div className="min-w-0 flex-1 space-y-1">
          <h2 className="break-words text-xl font-extrabold tracking-tight">{name}</h2>
          <p className="flex flex-wrap gap-x-3 text-sm text-muted">
            <span className="font-mono" title={m.infoHash}>
              {m.infoHash.slice(0, 12)}…
            </span>
            <span>{m.trackers ? `${m.trackers} tracker${m.trackers === 1 ? '' : 's'}` : 'No trackers, peers via DHT'}</span>
            {t && t.size > 0 && <span>{bytes(t.size)}</span>}
            {t && t.files.length > 0 && <span>{t.peers} peers</span>}
          </p>
        </div>
      </header>

      <div className="border-t border-white/5 p-5">
        {!t ? (
          <div className="flex flex-wrap gap-3">
            <Button className="bg-white font-bold text-black hover:bg-white/85" onPress={() => start('play')} isDisabled={add.isPending}>
              {add.isPending && mode !== 'download' ? <Spinner size="sm" color="current" /> : <Play className="size-4 fill-current" />}
              Play
            </Button>
            <Button variant="secondary" onPress={() => start('download')} isDisabled={add.isPending}>
              <Download className="size-4" />
              Download
            </Button>
          </div>
        ) : t.status === 'error' ? (
          <p className="flex items-start gap-2 text-sm text-danger" role="alert">
            <CircleAlert className="mt-0.5 size-4 shrink-0" />
            {t.error || 'This torrent failed to start.'}
          </p>
        ) : t.status === 'waiting_interface' ? (
          <p className="flex items-start gap-2 text-sm text-warning">
            <ShieldAlert className="mt-0.5 size-4 shrink-0" />
            Waiting for the VPN interface to come up before contacting peers.
          </p>
        ) : t.files.length === 0 ? (
          <p className="flex items-center gap-3 text-sm text-muted" role="status">
            <Spinner size="sm" color="accent" />
            Asking peers for the file list{t.peers ? ` (${t.peers} connected)` : ''}…
          </p>
        ) : single ? (
          <p className="flex items-center gap-3 text-sm text-muted" role="status">
            <Spinner size="sm" color="accent" />
            Starting {single.name}…
          </p>
        ) : (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-sm text-muted">
                {videos.length ? `${videos.length} video${videos.length === 1 ? '' : 's'}` : 'No video files'}
                {others > 0 && ` · ${others} other file${others === 1 ? '' : 's'}`}
              </p>
              {downloading ? (
                <Link to="/downloads" className="text-sm font-semibold text-accent underline-offset-4 hover:underline">
                  Downloading. View in Downloads →
                </Link>
              ) : (
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={promote.isPending}
                  onPress={() =>
                    promote.mutate(t.id, {
                      onSuccess: () => toast('Download started', { description: name, variant: 'success' }),
                      onError: (e) => toast('Couldn’t start the download', { description: e.message, variant: 'danger' }),
                    })
                  }
                >
                  <Download className="size-4" />
                  Download all
                </Button>
              )}
            </div>
            {videos.length > 0 && (
              <ul className="divide-y divide-white/5 overflow-hidden rounded-xl ring-1 ring-white/5">
                {videos.map((f) => (
                  <li key={f.index} className="flex items-center gap-3 px-3 py-2.5 hover:bg-white/5">
                    <FileVideo className="size-4 shrink-0 text-muted" />
                    <span className="min-w-0 flex-1 truncate text-sm" title={f.path}>
                      {f.name}
                    </span>
                    <span className="hidden shrink-0 text-xs text-muted sm:inline">{bytes(f.size)}</span>
                    <Button size="sm" className="shrink-0 bg-white font-bold text-black hover:bg-white/85" onPress={() => watch(f)}>
                      <Play className="size-3.5 fill-current" />
                      Play
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </div>
    </article>
  )
}
