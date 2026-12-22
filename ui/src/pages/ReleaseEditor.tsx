// SPDX-License-Identifier: MIT
//
// New release: version, requires and notes create a draft (POST .../releases), then the
// editor opens on it for files. Edit release: notes are editable in any state, requires
// and files only while it's a draft (§8 PATCH rules), then Publish.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Eye, FileText, Lock, Save, Send, Trash2 } from 'lucide-react'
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
import { ErrorAlert, ErrorState } from '../components/States'
import { useToast } from '../components/Toasts'
import { Uploader } from '../components/Uploader'
import { isValid } from '../lib/semver'
import { Button, ButtonLink, EmptyState, Field, Muted, PageHeader, Panel, controlClass } from '../components/kit'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'

function NoPermission({ product }: { product: string }) {
  return (
    <EmptyState icon={Lock} title="Publishers only" actions={<ButtonLink to={`/p/${encodeURIComponent(product)}`}>Back to {product}</ButtonLink>}>
      Creating and editing releases needs the publisher role. Ask an administrator if you need it.
    </EmptyState>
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
    <form onSubmit={submit} noValidate className="flex flex-col gap-6">
      <PageHeader title="New release" subtitle="Creates a draft. You upload its files next, then publish." />
      <Panel title="Release" label="Release">
        <div className="flex flex-col gap-5">
          <Field
            label="Version"
            htmlFor="version"
            className="max-w-sm"
            error={touched && !vOk ? 'Use a semantic version, like 1.4.0 or 1.4.0-beta.1.' : undefined}
            hint="Semantic version. Build metadata (+…) is kept but ignored for ordering."
          >
            <Input
              id="version"
              className={`${controlClass} font-mono`}
              value={version}
              placeholder="1.4.0 or 1.4.0-beta.1"
              autoComplete="off"
              aria-invalid={touched && !vOk}
              onChange={(e) => setVersion(e.target.value)}
              onBlur={() => setTouched(true)}
            />
          </Field>
          <RequiresEditor rows={rows} onChange={setRows} />
          <NotesEditor value={notes} onChange={setNotes} />
        </div>
      </Panel>
      <ErrorAlert error={m.error} />
      <div className="flex flex-wrap justify-end gap-2">
        <ButtonLink to={`/p/${encodeURIComponent(product)}`}>Cancel</ButtonLink>
        <Button variant="primary" type="submit" busy={m.isPending}>
          Create draft
        </Button>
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
      <div className="flex flex-col gap-6" aria-busy="true" aria-label="Loading release">
        <Skeleton className="h-8 w-1/3" />
        <div className="flex flex-col gap-3 rounded-xl border bg-card p-5 shadow-panel">
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-48 w-full" />
        </div>
      </div>
    )
  }
  if (q.error) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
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
      <PageHeader
        title={
          <>
            {draft ? 'Edit draft ' : 'Edit notes of '}
            <span className="font-mono">{r.version}</span>
          </>
        }
        badges={<StateBadge state={r.state} />}
        subtitle={draft ? 'Upload the files, check the notes, then publish.' : 'Published releases are frozen; only the notes can change.'}
        actions={
          draft ? (
            <Button variant="danger" icon={Trash2} onClick={() => setDialog('delete')}>
              Delete draft
            </Button>
          ) : (
            <ButtonLink to={releaseUrl} icon={Eye}>
              View release
            </ButtonLink>
          )
        }
      />

      <Panel title="Details" label="Details">
        <div className="flex flex-col gap-5">
          <Field label="Version" htmlFor="version" className="max-w-sm">
            <Input id="version" className={`${controlClass} font-mono`} value={r.version} readOnly />
          </Field>
          <RequiresEditor rows={rows} onChange={setRows} readOnly={!draft} />
          <NotesEditor value={notes} onChange={setNotes} />
          <ErrorAlert error={save.error} />
          <div className="flex flex-wrap items-center justify-end gap-3 border-t border-border-subtle pt-4">
            {dirty && <Muted className="text-[0.8125rem]">Unsaved changes</Muted>}
            <Button icon={Save} onClick={() => save.mutate()} disabled={!dirty || !!reqError} busy={save.isPending}>
              Save
            </Button>
          </div>
        </div>
      </Panel>

      <Panel
        title="Files"
        flush
        note={platformsWith.length ? `Installable on ${platformsWith.join(', ')}.` : 'Needs at least one installable file to publish.'}
      >
        {r.artifacts.length > 0 ? (
          <ArtifactList
            artifacts={r.artifacts}
            published={r.state === 'published'}
            onDelete={draft ? (a) => removeArtifact.mutate(a) : undefined}
            deleting={removing}
          />
        ) : (
          !draft && <EmptyState icon={FileText} dashed={false} title="No files" />
        )}
        {removeArtifact.error && (
          <div className="p-4">
            <ErrorAlert error={removeArtifact.error} />
          </div>
        )}
        {draft && (
          <div className="flex flex-col gap-3 border-t border-border-subtle p-4 first:border-t-0">
            <Uploader product={product} version={r.version} artifacts={r.artifacts} platforms={platforms.data ?? []} onUploaded={refresh} />
            {platforms.error && <ErrorAlert error={platforms.error} />}
          </div>
        )}
      </Panel>

      {draft && (
        <div className="flex flex-wrap items-center justify-end gap-3">
          {dirty && <Muted className="text-[0.8125rem]">Save your notes before publishing.</Muted>}
          <Button variant="primary" icon={Send} className="h-10 px-5" onClick={() => setDialog('publish')} disabled={dirty}>
            Publish…
          </Button>
        </div>
      )}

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
          alert
          tone="danger"
          title={`Delete draft ${r.version}?`}
          description="The draft and its uploaded artifacts are removed. This can’t be undone."
          onClose={() => setDialog(null)}
          busy={del.isPending}
          footer={
            <>
              <Button onClick={() => setDialog(null)} disabled={del.isPending} data-autofocus>
                Cancel
              </Button>
              <Button variant="danger-solid" onClick={() => del.mutate()} busy={del.isPending}>
                Delete draft
              </Button>
            </>
          }
        >
          {del.error ? <ErrorAlert error={del.error} /> : null}
        </Dialog>
      )}
    </>
  )
}
