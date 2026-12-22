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
import { Badge, Button, Field, Hint, Mono, Notice, SectionHead, controlClass } from '../components/kit'
import { Input } from '@/components/ui/input'
import { KeyRound, Plus, RefreshCw, X } from 'lucide-react'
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
    <div className="flex flex-col gap-3">
      <SectionHead
        title="Platforms"
        description="Targets this product ships for. Each release has at most one installable file per platform."
        actions={
          <Button small icon={Plus} onClick={() => setAdding(true)}>
            Add platform
          </Button>
        }
      />
      {q.isPending ? (
        <LoadingRows cols={2} rows={1} />
      ) : q.error ? (
        <ErrorAlert error={q.error} />
      ) : (
        <div className="flex flex-wrap gap-2" aria-label="Platforms">
          {q.data.map((pl) => (
            <span key={pl.slug} className="inline-flex h-7 items-center gap-1.5 rounded-md border bg-surface-sunken ps-2.5 pe-1 text-[0.8125rem] data-[any=true]:pe-2.5" data-any={pl.slug === 'any'}>
              <Mono className="font-medium">{pl.slug}</Mono>
              {pl.name && pl.name !== pl.slug && <span className="text-muted-foreground">{pl.name}</span>}
              {pl.slug !== 'any' && (
                <button
                  type="button"
                  className="inline-flex size-5 items-center justify-center rounded-sm text-muted-foreground outline-none hover:bg-muted hover:text-destructive focus-visible:ring-[3px] focus-visible:ring-ring/50"
                  aria-label={`Remove platform ${pl.slug}`}
                  title={`Remove platform ${pl.slug}`}
                  onClick={() => (del.reset(), setRemoving(pl))}
                >
                  <X className="size-3.5" aria-hidden="true" />
                </button>
              )}
            </span>
          ))}
        </div>
      )}
      {adding && <AddPlatform product={product} onClose={() => setAdding(false)} />}
      {removing && (
        <Dialog
          alert
          tone="danger"
          title={`Remove platform ${removing.slug}?`}
          description="Only possible while no file in any release uses it."
          onClose={() => setRemoving(null)}
          busy={del.isPending}
          footer={
            <>
              <Button onClick={() => setRemoving(null)} disabled={del.isPending} data-autofocus>
                Cancel
              </Button>
              <Button variant="danger-solid" onClick={() => del.mutate(removing)} busy={del.isPending}>
                Remove
              </Button>
            </>
          }
        >
          {del.error ? <ErrorAlert error={del.error} /> : null}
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
          <Button onClick={onClose} disabled={m.isPending}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" form="add-platform" busy={m.isPending}>
            Add platform
          </Button>
        </>
      }
    >
      <form
        id="add-platform"
        className="flex flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          setTouched(true)
          if (ok) m.mutate()
        }}
      >
        <Field
          label="Slug"
          htmlFor="ap-slug"
          error={touched && !ok ? 'Lowercase letters, digits and dashes.' : undefined}
          hint={
            <>
              Clients send it as <code className="font-mono">platform=</code>. For example <code className="font-mono">linux-amd64</code>,{' '}
              <code className="font-mono">macos-arm64</code>, <code className="font-mono">android</code>.
            </>
          }
        >
          <Input
            id="ap-slug"
            className={`${controlClass} font-mono`}
            value={slug}
            placeholder="windows-x64"
            aria-invalid={touched && !ok}
            onChange={(e) => setSlug(e.target.value)}
          />
        </Field>
        <Field label="Name" htmlFor="ap-name">
          <Input id="ap-name" className={controlClass} value={name} placeholder="Windows (x64)" onChange={(e) => setName(e.target.value)} />
        </Field>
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
    <div className="flex flex-col gap-3">
      <SectionHead
        title={
          <span className="inline-flex items-center gap-2">
            Install key
            <Badge tone={p.install_key ? 'success' : 'neutral'} testId={`install-key-${p.slug}`}>
              {p.install_key ? 'Required' : 'Off'}
            </Badge>
          </span>
        }
        description={
          p.install_key
            ? 'Install endpoints require X-Hangar-Install-Key. Requests without it get 401 and nothing is stored.'
            : 'Not required. Anyone who knows an install ID can read its manifest or post a report for it.'
        }
        actions={
          <>
            <Button small icon={p.install_key ? RefreshCw : KeyRound} onClick={() => setDialog('rotate')}>
              {p.install_key ? 'Rotate key' : 'Create key'}
            </Button>
            {p.install_key && (
              <Button small variant="danger" onClick={() => (remove.reset(), setDialog('remove'))}>
                Remove
              </Button>
            )}
          </>
        }
      />
      <Hint>
        Install IDs are not secrets: they are often a serial number, a MAC address or a UUID anyone with the install can read. A key keeps strangers from
        posting reports or registering installs.
      </Hint>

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
          tone={!key && p.install_key ? 'warning' : undefined}
          onClose={close}
          busy={rotate.isPending}
          footer={
            key ? (
              <Button variant="primary" onClick={close} data-autofocus>
                I’ve stored it
              </Button>
            ) : (
              <>
                <Button onClick={close} disabled={rotate.isPending}>
                  Cancel
                </Button>
                <Button variant="primary" onClick={() => rotate.mutate()} busy={rotate.isPending}>
                  {p.install_key ? 'Rotate key' : 'Create key'}
                </Button>
              </>
            )
          }
        >
          {key ? (
            <>
              <div className="flex items-center gap-2 rounded-lg border bg-surface-sunken py-1.5 ps-3.5 pe-1.5" data-testid="install-key-value">
                <span className="min-w-0 flex-1 font-mono text-[0.8125rem] break-all">{key}</span>
                <CopyButton value={key} label="Copy install key" />
              </div>
              <Notice tone="warning">
                <p className="m-0">Send it as the X-Hangar-Install-Key header. It can’t be shown again; rotate it if you lose it.</p>
              </Notice>
            </>
          ) : rotate.error ? (
            <ErrorAlert error={rotate.error} />
          ) : null}
        </Dialog>
      )}
      {dialog === 'remove' && (
        <Dialog
          alert
          tone="danger"
          title="Remove the install key?"
          description="Install endpoints will accept requests without a key again."
          onClose={() => setDialog(null)}
          busy={remove.isPending}
          footer={
            <>
              <Button onClick={() => setDialog(null)} disabled={remove.isPending} data-autofocus>
                Cancel
              </Button>
              <Button variant="danger-solid" onClick={() => remove.mutate()} busy={remove.isPending}>
                Remove key
              </Button>
            </>
          }
        >
          {remove.error ? <ErrorAlert error={remove.error} /> : null}
        </Dialog>
      )}
    </div>
  )
}
