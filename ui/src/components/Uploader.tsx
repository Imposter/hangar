// SPDX-License-Identifier: MIT
//
// Drag-and-drop file upload. Dropped files are staged first, each with a platform picker
// and an installable/extra toggle (sent as `X-Hangar-Platform` and `X-Hangar-Role`).
// "Upload" then hashes each file (SHA-256, streamed in a Web Worker; see hash/sha256.ts
// for why not Web Crypto) and uploads it with XHR, so the progress bar is real, with the
// digest in `X-Hangar-SHA256` so the server can refuse a corrupted upload (422).
import { useRef, useState, type DragEvent } from 'react'
import type { Artifact, ArtifactRole, Platform } from '../api/types'
import { uploadArtifact } from '../api/upload'
import { hashFile } from '../hash/hashFile'
import { bytes, guessPlatform, guessRole } from '../lib/format'
import { ApiError } from '../api/client'
import { RotateCw, Upload, X } from 'lucide-react'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { cn } from '@/lib/cn'
import { Badge, Button, FieldError, IconButton, controlClass } from './kit'

type Phase = 'ready' | 'queued' | 'hashing' | 'uploading' | 'done' | 'error'
interface Item {
  id: number
  file: File
  platform: string
  role: ArtifactRole
  phase: Phase
  progress: number
  sha256?: string
  error?: string
}

let seq = 0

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
  const [items, setItems] = useState<Item[]>([])
  const [over, setOver] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const queue = useRef<Promise<void>>(Promise.resolve())
  const slugs = platforms.length ? platforms.map((p) => p.slug) : ['any']

  const update = (id: number, patch: Partial<Item>) =>
    setItems((xs) => xs.map((x) => (x.id === id ? { ...x, ...patch } : x)))

  /** Another installable for the same platform: already uploaded under another name, or staged. */
  const conflict = (it: Item) =>
    it.role === 'installable' &&
    (artifacts.some((a) => a.role === 'installable' && a.platform === it.platform && a.name !== it.file.name) ||
      items.some(
        (o) =>
          o.id !== it.id &&
          o.role === 'installable' &&
          o.platform === it.platform &&
          o.phase !== 'done' &&
          o.phase !== 'error',
      ))

  async function run(item: Item) {
    try {
      update(item.id, { phase: 'hashing', progress: 0, error: undefined })
      const sha256 = await hashFile(item.file, (d, t) => update(item.id, { progress: t ? d / t : 1 }))
      update(item.id, { phase: 'uploading', progress: 0, sha256 })
      await uploadArtifact({
        product,
        version,
        file: item.file,
        platform: item.platform,
        role: item.role,
        sha256,
        onProgress: (l, t) => update(item.id, { progress: t ? l / t : 1 }),
      })
      update(item.id, { phase: 'done', progress: 1 })
      onUploaded()
    } catch (e) {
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
      added.push({ id: ++seq, file, platform, role, phase: 'ready', progress: 0 })
    }
    setItems((xs) => [...xs.filter((x) => x.phase !== 'done'), ...added])
  }

  function start(it: Item) {
    update(it.id, { phase: 'queued', error: undefined, progress: 0 })
    queue.current = queue.current.then(() => run(it))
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
            return (
              <li key={it.id} data-testid="upload-item" className="flex flex-col gap-2.5 px-4 py-3">
                <div className="flex flex-wrap items-center gap-2.5">
                  <span className="min-w-0 font-medium break-all">{it.file.name}</span>
                  <span className="text-[0.8125rem] text-muted-foreground tabular-nums">{bytes(it.file.size)}</span>
                  {artifacts.some((a) => a.name === it.file.name) && it.phase !== 'done' && <Badge tone="warning">replaces</Badge>}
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
                    {it.phase === 'done' && 'Uploaded'}
                    {it.phase === 'error' && 'Failed'}
                  </span>
                  {editable && (
                    <IconButton
                      small
                      icon={X}
                      label={`Remove ${it.file.name} from the list`}
                      onClick={() => setItems((xs) => xs.filter((x) => x.id !== it.id))}
                    />
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <label className="sr-only" htmlFor={`pl-${it.id}`}>
                    Platform for {it.file.name}
                  </label>
                  <NativeSelect
                    id={`pl-${it.id}`}
                    className={cn(controlClass, 'h-8 font-mono text-[0.8125rem]')}
                    value={it.platform}
                    disabled={!editable}
                    onChange={(e) => update(it.id, { platform: e.target.value })}
                  >
                    {slugs.map((s) => (
                      <NativeSelectOption key={s} value={s}>
                        {s}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                  <span className="inline-flex h-8 rounded-md border bg-surface-sunken p-0.5" role="group" aria-label={`Role of ${it.file.name}`}>
                    {(['installable', 'extra'] as const).map((r) => (
                      <button
                        key={r}
                        type="button"
                        aria-pressed={it.role === r}
                        disabled={!editable}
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
                {(it.phase === 'hashing' || it.phase === 'uploading') && (
                  <div
                    className="h-1.5 overflow-hidden rounded-full bg-neutral"
                    role="progressbar"
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={Math.round(it.progress * 100)}
                    aria-label={`${it.phase === 'hashing' ? 'Hashing' : 'Uploading'} ${it.file.name}`}
                  >
                    <span className="block h-full rounded-full bg-primary transition-[width]" style={{ width: `${Math.round(it.progress * 100)}%` }} />
                  </div>
                )}
                {it.error && (
                  <div className="flex items-center gap-2">
                    <span className="min-w-0 flex-1">
                      <FieldError>{it.error}</FieldError>
                    </span>
                    <Button small icon={RotateCw} disabled={clash} onClick={() => start(it)}>
                      Retry
                    </Button>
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
