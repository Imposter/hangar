// SPDX-License-Identifier: MIT
//
// Admin settings: products (create, rename, describe, delete) and their channels (add,
// delete when empty). §8: products get `stable` and `beta` on creation; a product can be
// deleted only without published releases, a channel only when empty.
import { useMutation } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api } from '../api/client'
import { useChannels, useInvalidateProduct, useProducts } from '../api/queries'
import type { Channel, Product } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Dialog } from '../components/Dialog'
import { Empty, ErrorAlert, ErrorState, LoadingRows } from '../components/States'
import { IconBox, IconPlus, IconTrash } from '../components/Icons'
import { useToast } from '../components/Toasts'
import { AdminOnly } from './Audit'
import { InstallKeySettings, PlatformSettings } from './SettingsExtra'

const SLUG = /^[a-z0-9][a-z0-9-]{0,62}$/

export function Settings() {
  const me = useMe()
  if (!can.admin(me)) return <AdminOnly />
  return <SettingsInner />
}

function SettingsInner() {
  const q = useProducts()
  const [params, setParams] = useSearchParams()
  const creating = params.get('new') === '1'
  const setCreating = (v: boolean) => setParams(v ? { new: '1' } : {}, { replace: true })

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Settings</h1>
          <p className="muted">Products, their channels and platforms, and install keys.</p>
        </div>
        <button className="btn btn-primary" onClick={() => setCreating(true)}>
          <IconPlus /> New product
        </button>
      </div>
      {q.isPending ? (
        <div className="panel">
          <LoadingRows cols={3} rows={3} />
        </div>
      ) : q.error ? (
        <div className="panel">
          <ErrorState error={q.error} onRetry={() => void q.refetch()} />
        </div>
      ) : q.data.length === 0 ? (
        <div className="panel">
          <Empty
            icon={<IconBox />}
            title="No products yet"
            actions={
              <button className="btn btn-primary" onClick={() => setCreating(true)}>
                Create a product
              </button>
            }
          >
            Each product gets a stable and a beta channel.
          </Empty>
        </div>
      ) : (
        <div className="stack">
          {q.data.map((p) => (
            <ProductSettings key={p.slug} product={p} />
          ))}
        </div>
      )}
      {creating && <CreateProduct onClose={() => setCreating(false)} />}
    </>
  )
}

function CreateProduct({ onClose }: { onClose: () => void }) {
  const invalidate = useInvalidateProduct()
  const toast = useToast()
  const [slug, setSlug] = useState('')
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [touched, setTouched] = useState(false)
  const m = useMutation({
    mutationFn: () => api.createProduct({ slug, name: name.trim() || slug, description: description.trim() }),
    onSuccess: () => {
      void invalidate(slug)
      toast(`Created ${slug} with stable and beta channels.`)
      onClose()
    },
  })
  const ok = SLUG.test(slug)
  function submit(e: FormEvent) {
    e.preventDefault()
    setTouched(true)
    if (ok) m.mutate()
  }
  return (
    <Dialog
      title="New product"
      description="Anything that takes updates: an app, a service, a board. It starts with stable and beta channels and the any platform."
      onClose={onClose}
      busy={m.isPending}
      footer={
        <>
          <button className="btn" onClick={onClose} disabled={m.isPending}>
            Cancel
          </button>
          <button className="btn btn-primary" form="new-product" type="submit" disabled={m.isPending}>
            {m.isPending ? 'Creating…' : 'Create product'}
          </button>
        </>
      }
    >
      <form id="new-product" className="stack" onSubmit={submit} noValidate>
        <div className="field">
          <label htmlFor="np-name">Name</label>
          <input
            id="np-name"
            className="input"
            value={name}
            placeholder="Acme Thermostat"
            onChange={(e) => {
              const n = e.target.value
              if (!slug || slug === slugify(name)) setSlug(slugify(n))
              setName(n)
            }}
          />
        </div>
        <div className="field">
          <label htmlFor="np-slug">Slug</label>
          <input
            id="np-slug"
            className="input mono"
            value={slug}
            aria-invalid={touched && !ok}
            placeholder="acme-thermostat"
            onChange={(e) => setSlug(e.target.value)}
          />
          {touched && !ok ? (
            <span className="field-error">Lowercase letters, digits and dashes; starts with a letter or digit.</span>
          ) : (
            <span className="hint">Used in client URLs: /v1/{slug || 'slug'}/stable/manifest.json. It can’t change.</span>
          )}
        </div>
        <div className="field">
          <label htmlFor="np-desc">Description</label>
          <textarea id="np-desc" className="textarea" rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </div>
        <ErrorAlert error={m.error} />
      </form>
    </Dialog>
  )
}

const slugify = (s: string) =>
  s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 63)

function ProductSettings({ product: p }: { product: Product }) {
  const invalidate = useInvalidateProduct()
  const toast = useToast()
  const channels = useChannels(p.slug)
  const [name, setName] = useState(p.name)
  const [description, setDescription] = useState(p.description)
  const [confirm, setConfirm] = useState<{ kind: 'product' } | { kind: 'channel'; channel: Channel } | null>(null)
  const [adding, setAdding] = useState(false)
  const dirty = name !== p.name || description !== p.description

  const save = useMutation({
    mutationFn: () => api.updateProduct(p.slug, { name: name.trim(), description: description.trim() }),
    onSuccess: () => {
      void invalidate(p.slug)
      toast('Saved.')
    },
  })
  const del = useMutation({
    mutationFn: async () => {
      if (confirm?.kind === 'channel') await api.deleteChannel(p.slug, confirm.channel.slug)
      else await api.deleteProduct(p.slug)
    },
    onSuccess: () => {
      void invalidate(p.slug)
      toast(confirm?.kind === 'channel' ? `Channel ${confirm.channel.slug} deleted.` : `Product ${p.slug} deleted.`)
      setConfirm(null)
    },
  })

  return (
    <section className="panel" aria-label={p.name}>
      <div className="panel-head">
        <div>
          <h2>{p.name}</h2>
          <span className="mono small muted">{p.slug}</span>
        </div>
        <button className="btn btn-sm btn-danger-outline" onClick={() => (del.reset(), setConfirm({ kind: 'product' }))}>
          <IconTrash /> Delete
        </button>
      </div>
      <div className="panel-body stack">
        <form
          className="form-grid"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <div className="field">
            <label htmlFor={`name-${p.slug}`}>Name</label>
            <input id={`name-${p.slug}`} className="input" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor={`desc-${p.slug}`}>Description</label>
            <input id={`desc-${p.slug}`} className="input" value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          {(dirty || save.error) && (
            <div className="row" style={{ gridColumn: '1 / -1', justifyContent: 'flex-end' }}>
              <div className="grow">
                <ErrorAlert error={save.error} />
              </div>
              <button className="btn btn-primary btn-sm" type="submit" disabled={!dirty || save.isPending}>
                {save.isPending ? 'Saving…' : 'Save'}
              </button>
            </div>
          )}
        </form>

        <div className="stack-sm">
          <div className="row" style={{ justifyContent: 'space-between' }}>
            <h3>Channels</h3>
            <button className="btn btn-sm" onClick={() => setAdding(true)}>
              <IconPlus /> Add channel
            </button>
          </div>
          {channels.isPending ? (
            <LoadingRows cols={3} rows={2} />
          ) : channels.error ? (
            <ErrorAlert error={channels.error} />
          ) : channels.data.length === 0 ? (
            <p className="muted">No channels.</p>
          ) : (
            <div className="table-wrap panel">
              <table className="table stackable">
                <thead>
                  <tr>
                    <th>Channel</th>
                    <th>Current release</th>
                    <th className="num">
                      <span className="sr-only">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {channels.data.map((c) => (
                    <tr key={c.slug}>
                      <td className="primary-cell" data-label="Channel">
                        {c.name || c.slug} <span className="mono small muted">{c.slug}</span>
                      </td>
                      <td data-label="Current">
                        {c.current ? <code>{c.current.version}</code> : <span className="muted">empty</span>}
                      </td>
                      <td className="num" data-label="">
                        <button
                          className="btn btn-ghost btn-sm"
                          disabled={!!c.current}
                          title={c.current ? 'Only an empty channel can be deleted' : `Delete ${c.slug}`}
                          aria-label={`Delete channel ${c.slug}`}
                          onClick={() => (del.reset(), setConfirm({ kind: 'channel', channel: c }))}
                        >
                          <IconTrash />
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
        <PlatformSettings product={p.slug} />
        <InstallKeySettings product={p} />
      </div>

      {adding && <AddChannel product={p.slug} onClose={() => setAdding(false)} />}
      {confirm && (
        <Dialog
          title={confirm.kind === 'product' ? `Delete ${p.slug}?` : `Delete channel ${confirm.channel.slug}?`}
          description={
            confirm.kind === 'product'
              ? 'Only possible while it has no published releases. Drafts are deleted with it.'
              : 'Clients that ask this channel for a manifest will get 404.'
          }
          onClose={() => setConfirm(null)}
          busy={del.isPending}
          footer={
            <>
              <button className="btn" onClick={() => setConfirm(null)} disabled={del.isPending}>
                Cancel
              </button>
              <button className="btn btn-danger" onClick={() => del.mutate()} disabled={del.isPending}>
                {del.isPending ? 'Deleting…' : 'Delete'}
              </button>
            </>
          }
        >
          <ErrorAlert error={del.error} />
        </Dialog>
      )}
    </section>
  )
}

function AddChannel({ product, onClose }: { product: string; onClose: () => void }) {
  const invalidate = useInvalidateProduct()
  const [slug, setSlug] = useState('')
  const [name, setName] = useState('')
  const [touched, setTouched] = useState(false)
  const ok = SLUG.test(slug)
  const m = useMutation({
    mutationFn: () => api.createChannel(product, { slug, name: name.trim() || slug }),
    onSuccess: () => {
      void invalidate(product)
      onClose()
    },
  })
  return (
    <Dialog
      title={`Add a channel to ${product}`}
      onClose={onClose}
      busy={m.isPending}
      footer={
        <>
          <button className="btn" onClick={onClose} disabled={m.isPending}>
            Cancel
          </button>
          <button className="btn btn-primary" type="submit" form="add-channel" disabled={m.isPending}>
            {m.isPending ? 'Adding…' : 'Add channel'}
          </button>
        </>
      }
    >
      <form
        id="add-channel"
        className="stack"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          setTouched(true)
          if (ok) m.mutate()
        }}
      >
        <div className="field">
          <label htmlFor="ac-slug">Slug</label>
          <input
            id="ac-slug"
            className="input mono"
            value={slug}
            placeholder="nightly"
            aria-invalid={touched && !ok}
            onChange={(e) => setSlug(e.target.value)}
          />
          {touched && !ok && <span className="field-error">Lowercase letters, digits and dashes.</span>}
        </div>
        <div className="field">
          <label htmlFor="ac-name">Name</label>
          <input id="ac-name" className="input" value={name} placeholder="Nightly" onChange={(e) => setName(e.target.value)} />
        </div>
        <ErrorAlert error={m.error} />
      </form>
    </Dialog>
  )
}
