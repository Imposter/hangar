// SPDX-License-Identifier: MIT
//
// New release: version, requires and notes create a draft (POST .../releases), then the
// editor opens on it for files. Edit release: notes are editable in any state, requires
// and files only while it's a draft (§8 PATCH rules), then Publish.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api } from '../api/client'
import { keys, useInvalidateProduct, usePlatforms, useRelease } from '../api/queries'
import type { Artifact, Release } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ArtifactList } from '../components/ArtifactList'
import { StateBadge } from '../components/Badges'
import { Dialog } from '../components/Dialog'
import { NotesEditor } from '../components/NotesEditor'
import { fromRows, RequiresEditor, rowsError, toRows, type Row } from '../components/Requires'
import { PublishDialog } from '../components/PublishDialog'
import { Empty, ErrorAlert, ErrorState, Skeleton } from '../components/States'
import { IconLock } from '../components/Icons'
import { useToast } from '../components/Toasts'
import { Uploader } from '../components/Uploader'
import { isValid } from '../lib/semver'

function NoPermission({ product }: { product: string }) {
  return (
    <div className="panel">
      <Empty
        icon={<IconLock />}
        title="Publishers only"
        actions={
          <Link className="btn" to={`/p/${encodeURIComponent(product)}`}>
            Back to {product}
          </Link>
        }
      >
        Creating and editing releases needs the publisher role. Ask an administrator if you need it.
      </Empty>
    </div>
  )
}

function Crumbs({ product, version }: { product: string; version?: string }) {
  const base = `/p/${encodeURIComponent(product)}`
  return (
    <div className="crumbs">
      <Link to="/">Products</Link>
      <span>/</span>
      <Link to={base}>{product}</Link>
      <span>/</span>
      {version && (
        <>
          <Link to={`${base}/releases/${encodeURIComponent(version)}`}>{version}</Link>
          <span>/</span>
        </>
      )}
    </div>
  )
}

export function NewRelease() {
  const { product = '' } = useParams()
  const me = useMe()
  const nav = useNavigate()
  const invalidate = useInvalidateProduct()
  const [version, setVersion] = useState('')
  const [rows, setRows] = useState<Row[]>([])
  const [notes, setNotes] = useState('')
  const [touched, setTouched] = useState(false)
  const m = useMutation({
    mutationFn: () => api.createRelease(product, { version: version.trim(), notes, requires: fromRows(rows) }),
    onSuccess: (r) => {
      void invalidate(product)
      nav(`/p/${encodeURIComponent(product)}/releases/${encodeURIComponent(r.version || version.trim())}/edit`)
    },
  })
  if (!can.publish(me)) return <NoPermission product={product} />
  const vOk = isValid(version)

  function submit(e: FormEvent) {
    e.preventDefault()
    setTouched(true)
    if (vOk && !rowsError(rows)) m.mutate()
  }

  return (
    <form onSubmit={submit} noValidate>
      <div className="page-head">
        <div>
          <Crumbs product={product} />
          <h1>New release</h1>
          <p className="muted">Creates a draft. You upload its files next, then publish.</p>
        </div>
      </div>
      <div className="stack">
        <section className="panel panel-body stack">
          <div className="form-grid">
            <div className="field">
              <label htmlFor="version">Version</label>
              <input
                id="version"
                className="input mono"
                value={version}
                placeholder="1.4.0 or 1.4.0-beta.1"
                autoComplete="off"
                aria-invalid={touched && !vOk}
                onChange={(e) => setVersion(e.target.value)}
                onBlur={() => setTouched(true)}
              />
              {touched && !vOk ? (
                <span className="field-error">Use a semantic version, like 1.4.0 or 1.4.0-beta.1.</span>
              ) : (
                <span className="hint">Semantic version. Build metadata (+…) is kept but ignored for ordering.</span>
              )}
            </div>
          </div>
          <RequiresEditor rows={rows} onChange={setRows} />
          <NotesEditor value={notes} onChange={setNotes} />
        </section>
        <ErrorAlert error={m.error} />
        <div className="row" style={{ justifyContent: 'flex-end' }}>
          <Link className="btn" to={`/p/${encodeURIComponent(product)}`}>
            Cancel
          </Link>
          <button className="btn btn-primary" type="submit" disabled={m.isPending}>
            {m.isPending ? 'Creating…' : 'Create draft'}
          </button>
        </div>
      </div>
    </form>
  )
}

export function EditRelease() {
  const { product = '', version = '' } = useParams()
  const me = useMe()
  const q = useRelease(product, version)
  if (!can.publish(me)) return <NoPermission product={product} />
  if (q.isPending) {
    return (
      <div className="stack" aria-busy="true" aria-label="Loading release">
        <Skeleton width="30%" height="1.8rem" />
        <div className="panel panel-body stack-sm">
          <Skeleton width="100%" height="2.2rem" />
          <Skeleton width="100%" height="12rem" />
        </div>
      </div>
    )
  }
  if (q.error) {
    return (
      <div className="panel">
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      </div>
    )
  }
  return <Editor key={q.data.version} product={product} release={q.data} />
}

function Editor({ product, release: r }: { product: string; release: Release }) {
  const nav = useNavigate()
  const toast = useToast()
  const qc = useQueryClient()
  const invalidate = useInvalidateProduct()
  const [notes, setNotes] = useState(r.notes)
  const [rows, setRows] = useState<Row[]>(toRows(r.requires))
  const platforms = usePlatforms(product)
  const [dialog, setDialog] = useState<'publish' | 'delete' | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const draft = r.state === 'draft'
  const base = `/p/${encodeURIComponent(product)}`
  const releaseUrl = `${base}/releases/${encodeURIComponent(r.version)}`

  // Keep local edits, but follow server changes when there are none.
  const serverReq = JSON.stringify(r.requires)
  const [baseline, setBaseline] = useState({ notes: r.notes, requires: serverReq })
  const localReq = JSON.stringify(fromRows(rows))
  // When the server's copy changes (another tab, a refetch) and there are no local
  // edits, follow it. Adjusting state during render, as React recommends over an effect.
  const [seen, setSeen] = useState({ notes: r.notes, requires: serverReq })
  if (seen.notes !== r.notes || seen.requires !== serverReq) {
    setSeen({ notes: r.notes, requires: serverReq })
    if (notes === baseline.notes && localReq === baseline.requires) {
      setNotes(r.notes)
      setRows(toRows(r.requires))
      setBaseline({ notes: r.notes, requires: serverReq })
    }
  }

  const reqError = draft ? rowsError(rows) : null
  const dirty = notes !== baseline.notes || (draft && localReq !== baseline.requires)
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: keys.release(product, r.version) })
    void invalidate(product)
  }

  const save = useMutation({
    mutationFn: () =>
      api.updateRelease(product, r.version, draft ? { notes, requires: fromRows(rows) } : { notes }),
    onSuccess: () => {
      setBaseline({ notes, requires: localReq })
      toast('Saved.')
      refresh()
    },
  })
  const del = useMutation({
    mutationFn: () => api.deleteRelease(product, r.version),
    onSuccess: () => {
      void invalidate(product)
      toast(`Draft ${r.version} deleted.`)
      nav(base)
    },
  })
  const removeArtifact = useMutation({
    mutationFn: (a: Artifact) => {
      setRemoving(a.name)
      return api.deleteArtifact(product, r.version, a.name)
    },
    onSettled: () => {
      setRemoving(null)
      refresh()
    },
  })

  const installable = r.artifacts.filter((a) => a.role === 'installable')
  const platformsWith = [...new Set(installable.map((a) => a.platform))]

  return (
    <>
      <div className="page-head">
        <div>
          <Crumbs product={product} version={draft ? undefined : r.version} />
          <div className="row">
            <h1>
              {draft ? 'Edit draft ' : 'Edit notes of '}
              <span className="mono">{r.version}</span>
            </h1>
            <StateBadge state={r.state} />
          </div>
          {!draft && <p className="muted">Published releases are frozen; only the notes can change.</p>}
        </div>
        <div className="row">
          {draft && (
            <button className="btn btn-danger-outline" onClick={() => setDialog('delete')}>
              Delete draft
            </button>
          )}
          {!draft && (
            <Link className="btn" to={releaseUrl}>
              View release
            </Link>
          )}
        </div>
      </div>

      <div className="stack">
        <section className="panel panel-body stack" aria-label="Details">
          <div className="form-grid">
            <div className="field">
              <label htmlFor="version">Version</label>
              <input id="version" className="input mono" value={r.version} readOnly />
            </div>
          </div>
          <RequiresEditor rows={rows} onChange={setRows} readOnly={!draft} />
          <NotesEditor value={notes} onChange={setNotes} />
          <ErrorAlert error={save.error} />
          <div className="row" style={{ justifyContent: 'flex-end' }}>
            {dirty && <span className="muted small">Unsaved changes</span>}
            <button className="btn" onClick={() => save.mutate()} disabled={!dirty || !!reqError || save.isPending}>
              {save.isPending ? 'Saving…' : 'Save'}
            </button>
          </div>
        </section>

        <section className="panel" aria-labelledby="art-h">
          <div className="panel-head">
            <h2 id="art-h">Files</h2>
            <span className="muted small">
              {platformsWith.length
                ? `Installable on ${platformsWith.join(', ')}.`
                : 'Needs at least one installable file to publish.'}
            </span>
          </div>
          {r.artifacts.length > 0 ? (
            <ArtifactList
              artifacts={r.artifacts}
              published={r.state === 'published'}
              onDelete={draft ? (a) => removeArtifact.mutate(a) : undefined}
              deleting={removing}
            />
          ) : (
            !draft && <Empty title="No files" />
          )}
          {removeArtifact.error && (
            <div className="panel-body">
              <ErrorAlert error={removeArtifact.error} />
            </div>
          )}
          {draft && (
            <div className="panel-body">
              <Uploader
                product={product}
                version={r.version}
                artifacts={r.artifacts}
                platforms={platforms.data ?? []}
                onUploaded={refresh}
              />
              {platforms.error && <ErrorAlert error={platforms.error} />}
            </div>
          )}
        </section>

        {draft && (
          <div className="row" style={{ justifyContent: 'flex-end' }}>
            {dirty && <span className="muted small">Save your notes before publishing.</span>}
            <button className="btn btn-primary btn-lg" onClick={() => setDialog('publish')} disabled={dirty}>
              Publish…
            </button>
          </div>
        )}
      </div>

      {dialog === 'publish' && (
        <PublishDialog
          product={product}
          release={r}
          onClose={() => setDialog(null)}
          onPublished={(c) => {
            toast(c ? `${r.version} published and put on ${c}.` : `${r.version} published.`)
            nav(releaseUrl)
          }}
        />
      )}
      {dialog === 'delete' && (
        <Dialog
          title={`Delete draft ${r.version}?`}
          description="The draft and its uploaded artifacts are removed. This can’t be undone."
          onClose={() => setDialog(null)}
          busy={del.isPending}
          footer={
            <>
              <button className="btn" onClick={() => setDialog(null)} disabled={del.isPending}>
                Cancel
              </button>
              <button className="btn btn-danger" onClick={() => del.mutate()} disabled={del.isPending}>
                {del.isPending ? 'Deleting…' : 'Delete draft'}
              </button>
            </>
          }
        >
          <ErrorAlert error={del.error} />
        </Dialog>
      )}
    </>
  )
}
