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
import { ErrorAlert, ErrorState, LoadingRows } from '../components/States'
import { DataTable, Row, Td, Th } from '../components/DataTable'
import { Button, EmptyState, Field, IconButton, Mono, Muted, PageHeader, Panel, SectionHead, controlClass } from '../components/kit'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Package, Plus, Save, Trash2 } from 'lucide-react'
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
      <PageHeader
        title="Settings"
        subtitle="Products, their channels and platforms, and install keys."
        actions={
          <Button variant="primary" icon={Plus} onClick={() => setCreating(true)}>
            New product
          </Button>
        }
      />
      {q.isPending ? (
        <Panel flush label="Loading products">
          <LoadingRows cols={3} rows={3} />
        </Panel>
      ) : q.error ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : q.data.length === 0 ? (
        <EmptyState
          icon={Package}
          title="No products yet"
          actions={
            <Button variant="primary" icon={Plus} onClick={() => setCreating(true)}>
              Create a product
            </Button>
          }
        >
          Each product gets a stable and a beta channel.
        </EmptyState>
      ) : (
        <div className="flex flex-col gap-6">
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
          <Button onClick={onClose} disabled={m.isPending}>
            Cancel
          </Button>
          <Button variant="primary" form="new-product" type="submit" busy={m.isPending}>
            Create product
          </Button>
        </>
      }
    >
      <form id="new-product" className="flex flex-col gap-4" onSubmit={submit} noValidate>
        <Field label="Name" htmlFor="np-name">
          <Input
            id="np-name"
            className={controlClass}
            value={name}
            placeholder="Acme Thermostat"
            onChange={(e) => {
              const n = e.target.value
              if (!slug || slug === slugify(name)) setSlug(slugify(n))
              setName(n)
            }}
          />
        </Field>
        <Field
          label="Slug"
          htmlFor="np-slug"
          error={touched && !ok ? 'Lowercase letters, digits and dashes; starts with a letter or digit.' : undefined}
          hint={`Used in client URLs: /v1/${slug || 'slug'}/stable/manifest.json. It can’t change.`}
        >
          <Input
            id="np-slug"
            className={`${controlClass} font-mono`}
            value={slug}
            aria-invalid={touched && !ok}
            placeholder="acme-thermostat"
            onChange={(e) => setSlug(e.target.value)}
          />
        </Field>
        <Field label="Description" htmlFor="np-desc">
          <Textarea id="np-desc" className={controlClass} rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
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
    <Panel
      title={p.name}
      note={<Mono>{p.slug}</Mono>}
      actions={
        <Button small variant="danger" icon={Trash2} onClick={() => (del.reset(), setConfirm({ kind: 'product' }))}>
          Delete
        </Button>
      }
    >
      <div className="flex flex-col gap-6">
        <form
          className="grid grid-cols-1 gap-4 sm:grid-cols-2"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <Field label="Name" htmlFor={`name-${p.slug}`}>
            <Input id={`name-${p.slug}`} className={controlClass} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label="Description" htmlFor={`desc-${p.slug}`}>
            <Input id={`desc-${p.slug}`} className={controlClass} value={description} onChange={(e) => setDescription(e.target.value)} />
          </Field>
          {(dirty || save.error) && (
            <div className="flex flex-wrap items-center justify-end gap-3 sm:col-span-2">
              <div className="min-w-0 flex-1">
                <ErrorAlert error={save.error} />
              </div>
              <Button small variant="primary" type="submit" icon={Save} disabled={!dirty} busy={save.isPending}>
                Save
              </Button>
            </div>
          )}
        </form>

        <div className="flex flex-col gap-3">
          <SectionHead
            title="Channels"
            actions={
              <Button small icon={Plus} onClick={() => setAdding(true)}>
                Add channel
              </Button>
            }
          />
          {channels.isPending ? (
            <LoadingRows cols={3} rows={2} />
          ) : channels.error ? (
            <ErrorAlert error={channels.error} />
          ) : channels.data.length === 0 ? (
            <Muted>No channels.</Muted>
          ) : (
            <div className="overflow-hidden rounded-lg border">
              <DataTable
                caption={`Channels of ${p.name}`}
                head={
                  <>
                    <Th>Channel</Th>
                    <Th>Current release</Th>
                    <Th numeric>
                      <span className="sr-only">Actions</span>
                    </Th>
                  </>
                }
              >
                {channels.data.map((c) => (
                  <Row key={c.slug}>
                    <Td className="font-medium">
                      {c.name || c.slug} <Mono className="ms-1 text-xs text-muted-foreground">{c.slug}</Mono>
                    </Td>
                    <Td label="Current">{c.current ? <Mono>{c.current.version}</Mono> : <Muted>empty</Muted>}</Td>
                    <Td numeric className="py-1.5">
                      <IconButton
                        small
                        icon={Trash2}
                        className="hover:text-destructive"
                        disabled={!!c.current}
                        title={c.current ? 'Only an empty channel can be deleted' : `Delete ${c.slug}`}
                        label={`Delete channel ${c.slug}`}
                        onClick={() => (del.reset(), setConfirm({ kind: 'channel', channel: c }))}
                      />
                    </Td>
                  </Row>
                ))}
              </DataTable>
            </div>
          )}
        </div>
        <PlatformSettings product={p.slug} />
        <InstallKeySettings product={p} />
      </div>

      {adding && <AddChannel product={p.slug} onClose={() => setAdding(false)} />}
      {confirm && (
        <Dialog
          alert
          tone="danger"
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
              <Button onClick={() => setConfirm(null)} disabled={del.isPending} data-autofocus>
                Cancel
              </Button>
              <Button variant="danger-solid" onClick={() => del.mutate()} busy={del.isPending}>
                Delete
              </Button>
            </>
          }
        >
          {del.error ? <ErrorAlert error={del.error} /> : null}
        </Dialog>
      )}
    </Panel>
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
          <Button onClick={onClose} disabled={m.isPending}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="add-channel" busy={m.isPending}>
            Add channel
          </Button>
        </>
      }
    >
      <form
        id="add-channel"
        className="flex flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          setTouched(true)
          if (ok) m.mutate()
        }}
      >
        <Field label="Slug" htmlFor="ac-slug" error={touched && !ok ? 'Lowercase letters, digits and dashes.' : undefined}>
          <Input
            id="ac-slug"
            className={`${controlClass} font-mono`}
            value={slug}
            placeholder="nightly"
            aria-invalid={touched && !ok}
            onChange={(e) => setSlug(e.target.value)}
          />
        </Field>
        <Field label="Name" htmlFor="ac-name">
          <Input id="ac-name" className={controlClass} value={name} placeholder="Nightly" onChange={(e) => setName(e.target.value)} />
        </Field>
        <ErrorAlert error={m.error} />
      </form>
    </Dialog>
  )
}
