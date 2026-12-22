// SPDX-License-Identifier: MIT
//
// Settings sections for a product's platforms (§2, §8) and its install key (§13.1).
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../api/client'
import { useInvalidateProduct, usePlatforms } from '../api/queries'
import type { Platform, Product } from '../api/types'
import { CopyButton } from '../components/CopyButton'
import { Dialog } from '../components/Dialog'
import { ErrorAlert, LoadingRows } from '../components/States'
import { IconAlert, IconPlus, IconTrash } from '../components/Icons'
import { useToast } from '../components/Toasts'

const SLUG = /^[a-z0-9][a-z0-9-]{0,62}$/

export function PlatformSettings({ product }: { product: string }) {
  const q = usePlatforms(product)
  const invalidate = useInvalidateProduct()
  const toast = useToast()
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<Platform | null>(null)
  const del = useMutation({
    mutationFn: (pl: Platform) => api.deletePlatform(product, pl.slug),
    onSuccess: (_d, pl) => {
      void invalidate(product)
      toast(`Platform ${pl.slug} removed.`)
      setRemoving(null)
    },
  })
  return (
    <div className="stack-sm">
      <div className="row" style={{ justifyContent: 'space-between' }}>
        <div>
          <h3>Platforms</h3>
          <p className="hint">Targets this product ships for. Each release has at most one installable file per platform.</p>
        </div>
        <button className="btn btn-sm" onClick={() => setAdding(true)}>
          <IconPlus /> Add platform
        </button>
      </div>
      {q.isPending ? (
        <LoadingRows cols={2} rows={1} />
      ) : q.error ? (
        <ErrorAlert error={q.error} />
      ) : (
        <div className="chips" aria-label="Platforms">
          {q.data.map((pl) => (
            <span key={pl.slug} className="badge" style={{ paddingRight: pl.slug === 'any' ? undefined : '0.15rem' }}>
              <span className="mono">{pl.slug}</span>
              {pl.name && pl.name !== pl.slug && <span className="muted">{pl.name}</span>}
              {pl.slug !== 'any' && (
                <button
                  className="btn btn-ghost btn-sm"
                  style={{ minHeight: 20, padding: '0 0.25rem' }}
                  aria-label={`Remove platform ${pl.slug}`}
                  onClick={() => (del.reset(), setRemoving(pl))}
                >
                  <IconTrash />
                </button>
              )}
            </span>
          ))}
        </div>
      )}
      {adding && <AddPlatform product={product} onClose={() => setAdding(false)} />}
      {removing && (
        <Dialog
          title={`Remove platform ${removing.slug}?`}
          description="Only possible while no file in any release uses it."
          onClose={() => setRemoving(null)}
          busy={del.isPending}
          footer={
            <>
              <button className="btn" onClick={() => setRemoving(null)} disabled={del.isPending}>
                Cancel
              </button>
              <button className="btn btn-danger" onClick={() => del.mutate(removing)} disabled={del.isPending}>
                {del.isPending ? 'Removing…' : 'Remove'}
              </button>
            </>
          }
        >
          <ErrorAlert error={del.error} />
        </Dialog>
      )}
    </div>
  )
}

function AddPlatform({ product, onClose }: { product: string; onClose: () => void }) {
  const invalidate = useInvalidateProduct()
  const [slug, setSlug] = useState('')
  const [name, setName] = useState('')
  const [touched, setTouched] = useState(false)
  const ok = SLUG.test(slug)
  const m = useMutation({
    mutationFn: () => api.createPlatform(product, { slug, name: name.trim() || slug }),
    onSuccess: () => {
      void invalidate(product)
      onClose()
    },
  })
  return (
    <Dialog
      title={`Add a platform to ${product}`}
      onClose={onClose}
      busy={m.isPending}
      footer={
        <>
          <button className="btn" onClick={onClose} disabled={m.isPending}>
            Cancel
          </button>
          <button className="btn btn-primary" type="submit" form="add-platform" disabled={m.isPending}>
            {m.isPending ? 'Adding…' : 'Add platform'}
          </button>
        </>
      }
    >
      <form
        id="add-platform"
        className="stack"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          setTouched(true)
          if (ok) m.mutate()
        }}
      >
        <div className="field">
          <label htmlFor="ap-slug">Slug</label>
          <input
            id="ap-slug"
            className="input mono"
            value={slug}
            placeholder="windows-x64"
            aria-invalid={touched && !ok}
            onChange={(e) => setSlug(e.target.value)}
          />
          {touched && !ok ? (
            <span className="field-error">Lowercase letters, digits and dashes.</span>
          ) : (
            <span className="hint">
              Clients send it as <code>platform=</code>. For example <code>linux-amd64</code>, <code>macos-arm64</code>,{' '}
              <code>android</code>.
            </span>
          )}
        </div>
        <div className="field">
          <label htmlFor="ap-name">Name</label>
          <input id="ap-name" className="input" value={name} placeholder="Windows (x64)" onChange={(e) => setName(e.target.value)} />
        </div>
        <ErrorAlert error={m.error} />
      </form>
    </Dialog>
  )
}

export function InstallKeySettings({ product: p }: { product: Product }) {
  const invalidate = useInvalidateProduct()
  const toast = useToast()
  const [dialog, setDialog] = useState<'rotate' | 'remove' | null>(null)
  const [key, setKey] = useState<string | null>(null)
  const rotate = useMutation({
    mutationFn: () => api.rotateInstallKey(p.slug),
    onSuccess: (k) => {
      setKey(k)
      void invalidate(p.slug)
    },
  })
  const remove = useMutation({
    mutationFn: () => api.removeInstallKey(p.slug),
    onSuccess: () => {
      void invalidate(p.slug)
      toast('Install key removed.')
      setDialog(null)
    },
  })
  const close = () => {
    setDialog(null)
    setKey(null)
    rotate.reset()
  }
  return (
    <div className="stack-sm">
      <div className="row" style={{ justifyContent: 'space-between' }}>
        <div>
          <h3>Install key</h3>
          <p className="hint">
            {p.install_key
              ? 'Install endpoints require X-Hangar-Install-Key. Requests without it get 401 and nothing is stored.'
              : 'Not required. Anyone who knows an install ID can read its manifest or post a report for it.'}
          </p>
        </div>
        <div className="row">
          <span className={`badge ${p.install_key ? 'badge-success' : 'badge-neutral'}`} data-testid={`install-key-${p.slug}`}>
            {p.install_key ? 'Required' : 'Off'}
          </span>
          <button className="btn btn-sm" onClick={() => setDialog('rotate')}>
            {p.install_key ? 'Rotate key' : 'Create key'}
          </button>
          {p.install_key && (
            <button className="btn btn-sm btn-danger-outline" onClick={() => (remove.reset(), setDialog('remove'))}>
              Remove
            </button>
          )}
        </div>
      </div>
      <p className="hint">
        Install IDs are not secrets: they are often a serial number, a MAC address or a UUID anyone with the install can
        read. A key keeps strangers from posting reports or registering installs.
      </p>

      {dialog === 'rotate' && (
        <Dialog
          title={key ? 'Copy the new install key' : p.install_key ? 'Rotate the install key?' : 'Create an install key?'}
          description={
            key
              ? 'This is the only time it is shown. Hangar keeps only a hash.'
              : p.install_key
                ? 'The old key stops working at once. Every install must be given the new key.'
                : 'From now on, install endpoints refuse requests without the key.'
          }
          onClose={close}
          busy={rotate.isPending}
          footer={
            key ? (
              <button className="btn btn-primary" onClick={close} data-autofocus>
                I’ve stored it
              </button>
            ) : (
              <>
                <button className="btn" onClick={close} disabled={rotate.isPending}>
                  Cancel
                </button>
                <button className="btn btn-primary" onClick={() => rotate.mutate()} disabled={rotate.isPending}>
                  {rotate.isPending ? 'Creating…' : p.install_key ? 'Rotate key' : 'Create key'}
                </button>
              </>
            )
          }
        >
          {key ? (
            <>
              <div className="secret" data-testid="install-key-value">
                <span className="grow">{key}</span>
                <CopyButton value={key} label="Copy install key" />
              </div>
              <div className="alert alert-warning">
                <IconAlert />
                <p>Send it as the X-Hangar-Install-Key header. It can’t be shown again; rotate it if you lose it.</p>
              </div>
            </>
          ) : (
            <ErrorAlert error={rotate.error} />
          )}
        </Dialog>
      )}
      {dialog === 'remove' && (
        <Dialog
          title="Remove the install key?"
          description="Install endpoints will accept requests without a key again."
          onClose={() => setDialog(null)}
          busy={remove.isPending}
          footer={
            <>
              <button className="btn" onClick={() => setDialog(null)} disabled={remove.isPending}>
                Cancel
              </button>
              <button className="btn btn-danger" onClick={() => remove.mutate()} disabled={remove.isPending}>
                {remove.isPending ? 'Removing…' : 'Remove key'}
              </button>
            </>
          }
        >
          <ErrorAlert error={remove.error} />
        </Dialog>
      )}
    </div>
  )
}
