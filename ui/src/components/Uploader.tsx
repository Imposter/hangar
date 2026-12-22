// SPDX-License-Identifier: MIT
//
// Drag-and-drop file upload. Dropped files are staged first, each with a platform picker
// and an installable/extra toggle (sent as `X-Hangar-Platform` and `X-Hangar-Role`).
// "Upload" then hashes each file (SHA-256, streamed in a Web Worker; see hash/sha256.ts
// for why not Web Crypto) and uploads it with XHR, so the progress bar is real, with the
// digest in `X-Hangar-SHA256` so the server can refuse a corrupted upload (422).
// Files over the server's single-request limit (`single_put_max` in /api/v1/info) go up
// in parts instead (§8.1, api/chunked.ts), with pause, resume and cancel; after a reload
// the user picks the same file again and the upload carries on where the server is.
import { useRef, useState, type DragEvent } from 'react'
import type { Artifact, ArtifactRole, Platform } from '../api/types'
import { uploadArtifact } from '../api/upload'
import {
  ChunkedUpload,
  DEFAULT_LIMITS,
  duration,
  eta,
  forgetUpload,
  isAborted,
  needsChunking,
  pendingUploads,
  sameFile,
  type StoredUpload,
  type UploadLimits,
} from '../api/chunked'
import { useInfo } from '../api/queries'
import { hashFile } from '../hash/hashFile'
import { bytes, guessPlatform, guessRole } from '../lib/format'
import { ApiError, request } from '../api/client'
import { Pause, Play, RotateCw, Upload, X } from 'lucide-react'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { cn } from '@/lib/cn'
import { Badge, Button, FieldError, IconButton, controlClass } from './kit'

type Phase = 'ready' | 'queued' | 'hashing' | 'uploading' | 'paused' | 'interrupted' | 'done' | 'error'
interface Item {
  id: number
  /** Null for an upload a reload interrupted, until the user picks the file again. */
  file: File | null
  name: string
  size: number
  platform: string
  role: ArtifactRole
  phase: Phase
  progress: number
  /** Chunked uploads: bytes the server has, and the smoothed rate in bytes/s. */
  sent?: number
  rate?: number
  chunked?: boolean
  sha256?: string
  error?: string
  stored?: StoredUpload
}

let seq = 0

function limitsFrom(info: ReturnType<typeof useInfo>['data']): UploadLimits {
  if (!info) return DEFAULT_LIMITS
  return {
    max_upload: info.max_upload,
    single_put_max: info.single_put_max,
    part_size_min: info.part_size_min ?? DEFAULT_LIMITS.part_size_min,
    part_size_max: info.part_size_max ?? DEFAULT_LIMITS.part_size_max,
  }
}

const interrupted = (product: string, version: string): Item[] =>
  pendingUploads(product, version).map((u) => ({
    id: ++seq,
    file: null,
    name: u.name,
    size: u.size,
    platform: u.platform,
    role: u.role,
    phase: 'interrupted',
    progress: 0,
    chunked: true,
    sha256: u.sha256,
    stored: u,
  }))

export function Uploader({
  product,
  version,
  artifacts,
  platforms,
  disabled,
  onUploaded,
}: {
  product: string
  version: string
  artifacts: Artifact[]
  platforms: Platform[]
  disabled?: boolean
  onUploaded: () => void
}) {
  const [items, setItems] = useState<Item[]>(() => interrupted(product, version))
  const [over, setOver] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const queue = useRef<Promise<void>>(Promise.resolve())
  const chunked = useRef(new Map<number, ChunkedUpload>())
  const info = useInfo()
  const limits = limitsFrom(info.data)
  const slugs = platforms.length ? platforms.map((p) => p.slug) : ['any']

  const update = (id: number, patch: Partial<Item>) =>
    setItems((xs) => xs.map((x) => (x.id === id ? { ...x, ...patch } : x)))
  const remove = (id: number) => setItems((xs) => xs.filter((x) => x.id !== id))

  /** Another installable for the same platform: already uploaded under another name, or staged. */
  const conflict = (it: Item) =>
    it.role === 'installable' &&
    (artifacts.some((a) => a.role === 'installable' && a.platform === it.platform && a.name !== it.name) ||
      items.some(
        (o) =>
          o.id !== it.id &&
          o.role === 'installable' &&
          o.platform === it.platform &&
          o.phase !== 'done' &&
          o.phase !== 'error' &&
          o.phase !== 'interrupted',
      ))

  async function runChunked(item: Item, file: File, sha256: string) {
    let up = chunked.current.get(item.id)
    if (!up) {
      up = new ChunkedUpload({
        product,
        version,
        file,
        platform: item.platform,
        role: item.role,
        sha256,
        limits,
        hashPart: (b) => hashFile(b),
        onProgress: (p) => update(item.id, { sent: p.sent, rate: p.rate, progress: p.total ? p.sent / p.total : 1 }),
      })
      chunked.current.set(item.id, up)
    }
    update(item.id, { phase: 'uploading', chunked: true })
    await up.run()
    chunked.current.delete(item.id)
  }

  async function run(item: Item) {
    const file = item.file
    if (!file) return
    try {
      let sha256 = item.sha256
      if (!sha256) {
        update(item.id, { phase: 'hashing', progress: 0, error: undefined })
        sha256 = await hashFile(file, (d, t) => update(item.id, { progress: t ? d / t : 1 }))
        update(item.id, { sha256 })
      }
      if (item.chunked || needsChunking(file.size, limits)) {
        await runChunked(item, file, sha256)
      } else {
        update(item.id, { phase: 'uploading', progress: 0 })
        try {
          await uploadArtifact({
            product,
            version,
            file,
            platform: item.platform,
            role: item.role,
            sha256,
            onProgress: (l, t) => update(item.id, { progress: t ? l / t : 1 }),
          })
        } catch (e) {
          // The limits weren't known yet, or changed: the server says to use parts.
          if (e instanceof ApiError && e.code === 'use_chunked_upload') await runChunked(item, file, sha256)
          else throw e
        }
      }
      update(item.id, { phase: 'done', progress: 1 })
      onUploaded()
    } catch (e) {
      if (isAborted(e)) {
        // Paused (or cancelled, in which case the item is already gone).
        update(item.id, { phase: 'paused' })
        return
      }
      chunked.current.delete(item.id)
      const msg =
        e instanceof ApiError
          ? e.status === 422
            ? 'Checksum mismatch: the server received different bytes than were hashed here. Try again.'
            : e.message
          : e instanceof Error
            ? e.message
            : String(e)
      update(item.id, { phase: 'error', error: msg })
    }
  }

  function add(files: FileList | File[]) {
    if (disabled) return
    const taken = new Set([
      ...artifacts.filter((a) => a.role === 'installable').map((a) => a.platform),
      ...items.filter((i) => i.role === 'installable' && i.phase !== 'done').map((i) => i.platform),
    ])
    const added: Item[] = []
    for (const file of Array.from(files)) {
      const platform = guessPlatform(file.name, slugs)
      const role = guessRole(file.name, taken.has(platform))
      if (role === 'installable') taken.add(platform)
      added.push({ id: ++seq, file, name: file.name, size: file.size, platform, role, phase: 'ready', progress: 0 })
    }
    setItems((xs) => [...xs.filter((x) => x.phase !== 'done'), ...added])
  }

  function start(it: Item) {
    const resuming = it.phase === 'paused'
    update(it.id, { phase: 'queued', error: undefined, ...(resuming ? {} : { progress: 0 }) })
    queue.current = queue.current.then(() => run(it))
  }

  function pause(it: Item) {
    chunked.current.get(it.id)?.pause()
  }

  async function cancel(it: Item) {
    const up = chunked.current.get(it.id)
    chunked.current.delete(it.id)
    remove(it.id)
    if (up) await up.cancel()
    else if (it.stored) {
      forgetUpload(product, version, it.name)
      await request(
        'DELETE',
        `/api/v1/products/${encodeURIComponent(product)}/releases/${encodeURIComponent(version)}/uploads/${encodeURIComponent(it.stored.id)}`,
      ).catch(() => {})
    }
  }

  /** The user picked the file of an interrupted upload again. */
  function reselect(it: Item, f: File | undefined) {
    if (!f || !it.stored) return
    const wrong = sameFile(f, it.stored)
    if (wrong) {
      update(it.id, { error: wrong })
      return
    }
    const next: Item = { ...it, file: f, phase: 'queued', error: undefined }
    update(it.id, { file: f, phase: 'queued', error: undefined })
    queue.current = queue.current.then(() => run(next))
  }

  function onDrop(e: DragEvent) {
    e.preventDefault()
    setOver(false)
    if (e.dataTransfer.files.length) add(e.dataTransfer.files)
  }

  const ready = items.filter((i) => i.phase === 'ready')
  const blocked = ready.some(conflict)

  return (
    <div className="flex flex-col gap-3">
      <div
        className={cn(
          'flex cursor-pointer flex-col items-center gap-1.5 rounded-xl border-2 border-dashed border-border-strong bg-surface-sunken px-6 py-7 text-center text-soft-foreground transition-colors outline-none',
          'hover:border-primary/60 hover:bg-bg-accent/50 focus-visible:ring-[3px] focus-visible:ring-ring/50',
          'data-[over=true]:border-primary data-[over=true]:bg-bg-accent',
          'aria-disabled:cursor-not-allowed aria-disabled:opacity-60 aria-disabled:hover:border-border-strong aria-disabled:hover:bg-surface-sunken',
        )}
        role="button"
        tabIndex={disabled ? -1 : 0}
        aria-disabled={disabled}
        aria-label="Upload files: drop files here or press to choose"
        data-over={over}
        data-testid="dropzone"
        onClick={() => !disabled && input.current?.click()}
        onKeyDown={(e) => {
          if ((e.key === 'Enter' || e.key === ' ') && !disabled) {
            e.preventDefault()
            input.current?.click()
          }
        }}
        onDragOver={(e) => {
          e.preventDefault()
          if (!disabled) setOver(true)
        }}
        onDragLeave={() => setOver(false)}
        onDrop={onDrop}
      >
        <span className="mb-1 inline-flex size-10 items-center justify-center rounded-full bg-card text-primary shadow-panel">
          <Upload className="size-5" aria-hidden="true" />
        </span>
        <span className="text-foreground">
          <strong className="font-semibold">Drop files here</strong> or click to choose
        </span>
        <span className="text-[0.8125rem] text-muted-foreground">
          One installable file per platform, plus any extra files (symbols, checksums) you want to keep.
        </span>
        <input
          ref={input}
          type="file"
          multiple
          hidden
          data-testid="file-input"
          onChange={(e) => {
            if (e.target.files) add(e.target.files)
            e.target.value = ''
          }}
        />
      </div>
      {items.length > 0 && (
        <ul className="m-0 flex list-none flex-col divide-y divide-border-subtle rounded-xl border bg-card p-0" aria-label="Uploads">
          {items.map((it) => {
            const editable = it.phase === 'ready' || it.phase === 'error'
            const clash = editable && conflict(it)
            const active = it.phase === 'hashing' || it.phase === 'uploading'
            const left = it.chunked && it.phase === 'uploading' && it.sent !== undefined ? eta({ sent: it.sent, total: it.size, rate: it.rate ?? 0 }) : null
            return (
              <li key={it.id} data-testid="upload-item" className="flex flex-col gap-2.5 px-4 py-3">
                <div className="flex flex-wrap items-center gap-2.5">
                  <span className="min-w-0 font-medium break-all">{it.name}</span>
                  <span className="text-[0.8125rem] text-muted-foreground tabular-nums">{bytes(it.size)}</span>
                  {it.chunked && <Badge tone="neutral">in parts</Badge>}
                  {artifacts.some((a) => a.name === it.name) && it.phase !== 'done' && <Badge tone="warning">replaces</Badge>}
                  <span className="flex-1" />
                  <span
                    className={cn(
                      'text-[0.8125rem] tabular-nums',
                      it.phase === 'error' ? 'text-destructive' : it.phase === 'done' ? 'text-success-foreground' : 'text-muted-foreground',
                    )}
                    aria-live="polite"
                  >
                    {it.phase === 'ready' && 'Ready'}
                    {it.phase === 'queued' && 'Waiting…'}
                    {it.phase === 'hashing' && `Hashing ${Math.round(it.progress * 100)}%`}
                    {it.phase === 'uploading' && `Uploading ${Math.round(it.progress * 100)}%`}
                    {it.phase === 'paused' && `Paused at ${Math.round(it.progress * 100)}%`}
                    {it.phase === 'interrupted' && 'Interrupted'}
                    {it.phase === 'done' && 'Uploaded'}
                    {it.phase === 'error' && 'Failed'}
                  </span>
                  {it.chunked && it.phase === 'uploading' && (
                    <Button small icon={Pause} onClick={() => pause(it)}>
                      Pause
                    </Button>
                  )}
                  {it.phase === 'paused' && (
                    <Button small icon={Play} onClick={() => start(it)}>
                      Resume
                    </Button>
                  )}
                  {it.chunked && (it.phase === 'uploading' || it.phase === 'paused' || it.phase === 'interrupted' || it.phase === 'queued') && (
                    <Button small variant="ghost" onClick={() => void cancel(it)}>
                      Cancel
                    </Button>
                  )}
                  {editable && !it.chunked && (
                    <IconButton small icon={X} label={`Remove ${it.name} from the list`} onClick={() => remove(it.id)} />
                  )}
                  {editable && it.chunked && (
                    <IconButton small icon={X} label={`Remove ${it.name} from the list`} onClick={() => void cancel(it)} />
                  )}
                </div>
                {it.phase === 'interrupted' ? (
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="min-w-0 flex-1 text-[0.8125rem] text-soft-foreground">
                      A reload stopped this upload. Choose the same file again to carry on from where the server is.
                    </span>
                    <label className={cn('cursor-pointer', 'inline-flex')}>
                      <input
                        type="file"
                        className="sr-only"
                        aria-label={`Choose ${it.name} again`}
                        data-testid={`reselect-${it.name}`}
                        onChange={(e) => {
                          reselect(it, e.target.files?.[0])
                          e.target.value = ''
                        }}
                      />
                      <span className="inline-flex h-8 items-center gap-1.5 rounded-md border bg-card px-3 text-[0.8125rem] font-medium shadow-xs hover:bg-muted">
                        <Upload className="size-3.5" aria-hidden="true" />
                        Choose {it.name} again
                      </span>
                    </label>
                  </div>
                ) : (
                  <div className="flex flex-wrap items-center gap-2">
                    <label className="sr-only" htmlFor={`pl-${it.id}`}>
                      Platform for {it.name}
                    </label>
                    <NativeSelect
                      id={`pl-${it.id}`}
                      className={cn(controlClass, 'h-8 font-mono text-[0.8125rem]')}
                      value={it.platform}
                      disabled={!editable || !!it.chunked}
                      onChange={(e) => update(it.id, { platform: e.target.value })}
                    >
                      {slugs.map((s) => (
                        <NativeSelectOption key={s} value={s}>
                          {s}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <span className="inline-flex h-8 rounded-md border bg-surface-sunken p-0.5" role="group" aria-label={`Role of ${it.name}`}>
                      {(['installable', 'extra'] as const).map((r) => (
                        <button
                          key={r}
                          type="button"
                          aria-pressed={it.role === r}
                          disabled={!editable || !!it.chunked}
                          onClick={() => update(it.id, { role: r })}
                          className="rounded-[5px] px-2.5 text-[0.8125rem] font-medium text-muted-foreground transition-colors outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-60 aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-sm"
                        >
                          {r === 'installable' ? 'Installable' : 'Extra'}
                        </button>
                      ))}
                    </span>
                    {clash && (
                      <span className="text-[0.8125rem] text-destructive" role="alert">
                        {it.platform} already has an installable file. Mark one as extra, or pick another platform.
                      </span>
                    )}
                  </div>
                )}
                {(active || it.phase === 'paused') && (
                  <div
                    className="h-1.5 overflow-hidden rounded-full bg-neutral"
                    role="progressbar"
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={Math.round(it.progress * 100)}
                    aria-label={`${it.phase === 'hashing' ? 'Hashing' : 'Uploading'} ${it.name}`}
                  >
                    <span
                      className={cn('block h-full rounded-full transition-[width]', it.phase === 'paused' ? 'bg-muted-foreground' : 'bg-primary')}
                      style={{ width: `${Math.round(it.progress * 100)}%` }}
                    />
                  </div>
                )}
                {it.chunked && it.sent !== undefined && (it.phase === 'uploading' || it.phase === 'paused') && (
                  <span className="text-[0.8125rem] text-muted-foreground tabular-nums" data-testid="upload-detail">
                    {`${it.phase === 'paused' ? 'Uploaded' : 'Uploading'} ${bytes(it.sent)} of ${bytes(it.size)}`}
                    {it.phase === 'uploading' && it.rate ? ` · ${bytes(Math.round(it.rate))}/s` : ''}
                    {left !== null ? ` · about ${duration(left)} left` : ''}
                  </span>
                )}
                {it.error && (
                  <div className="flex items-center gap-2">
                    <span className="min-w-0 flex-1">
                      <FieldError>{it.error}</FieldError>
                    </span>
                    {it.phase === 'error' && (
                      <Button small icon={RotateCw} disabled={clash} onClick={() => start(it)}>
                        {it.chunked ? 'Resume' : 'Retry'}
                      </Button>
                    )}
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {ready.length > 0 && (
        <div className="flex justify-end">
          <Button variant="primary" icon={Upload} onClick={() => ready.forEach(start)} disabled={blocked || disabled}>
            Upload {ready.length === 1 ? 'file' : `${ready.length} files`}
          </Button>
        </div>
      )}
    </div>
  )
}
