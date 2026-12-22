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
import { IconUpload, IconX } from './Icons'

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
    <div className="stack-sm">
      <div
        className="dropzone"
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
        <IconUpload />
        <span>
          <strong>Drop files here</strong> or click to choose
        </span>
        <span className="small">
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
        <ul className="uploads panel" aria-label="Uploads">
          {items.map((it) => {
            const editable = it.phase === 'ready' || it.phase === 'error'
            const clash = editable && conflict(it)
            return (
              <li key={it.id} data-testid="upload-item">
                <div className="artifact-line">
                  <span className="artifact-name">{it.file.name}</span>
                  <span className="muted small">{bytes(it.file.size)}</span>
                  {artifacts.some((a) => a.name === it.file.name) && it.phase !== 'done' && (
                    <span className="badge badge-warning">replaces</span>
                  )}
                  <span className="grow" />
                  <span className={`small ${it.phase === 'error' ? 'field-error' : 'muted'}`} aria-live="polite">
                    {it.phase === 'ready' && 'Ready'}
                    {it.phase === 'queued' && 'Waiting…'}
                    {it.phase === 'hashing' && `Hashing ${Math.round(it.progress * 100)}%`}
                    {it.phase === 'uploading' && `Uploading ${Math.round(it.progress * 100)}%`}
                    {it.phase === 'done' && 'Uploaded'}
                    {it.phase === 'error' && 'Failed'}
                  </span>
                  {editable && (
                    <button
                      className="btn btn-ghost btn-sm"
                      aria-label={`Remove ${it.file.name} from the list`}
                      onClick={() => setItems((xs) => xs.filter((x) => x.id !== it.id))}
                    >
                      <IconX />
                    </button>
                  )}
                </div>
                <div className="upload-controls">
                  <label className="sr-only" htmlFor={`pl-${it.id}`}>
                    Platform for {it.file.name}
                  </label>
                  <select
                    id={`pl-${it.id}`}
                    className="select"
                    value={it.platform}
                    disabled={!editable}
                    onChange={(e) => update(it.id, { platform: e.target.value })}
                  >
                    {slugs.map((s) => (
                      <option key={s} value={s}>
                        {s}
                      </option>
                    ))}
                  </select>
                  <span className="seg" role="group" aria-label={`Role of ${it.file.name}`}>
                    {(['installable', 'extra'] as const).map((r) => (
                      <button
                        key={r}
                        type="button"
                        aria-pressed={it.role === r}
                        disabled={!editable}
                        onClick={() => update(it.id, { role: r })}
                      >
                        {r === 'installable' ? 'Installable' : 'Extra'}
                      </button>
                    ))}
                  </span>
                  {clash && (
                    <span className="field-error small" role="alert">
                      {it.platform} already has an installable file. Mark one as extra, or pick another platform.
                    </span>
                  )}
                </div>
                {(it.phase === 'hashing' || it.phase === 'uploading') && (
                  <progress
                    max={1}
                    value={it.progress}
                    aria-label={`${it.phase === 'hashing' ? 'Hashing' : 'Uploading'} ${it.file.name}`}
                  />
                )}
                {it.error && (
                  <div className="row">
                    <span className="field-error grow">{it.error}</span>
                    <button className="btn btn-sm" disabled={clash} onClick={() => start(it)}>
                      Retry
                    </button>
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}
      {ready.length > 0 && (
        <div className="row" style={{ justifyContent: 'flex-end' }}>
          <button className="btn btn-primary" onClick={() => ready.forEach(start)} disabled={blocked || disabled}>
            <IconUpload /> Upload {ready.length === 1 ? 'file' : `${ready.length} files`}
          </button>
        </div>
      )}
    </div>
  )
}
