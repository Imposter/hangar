// SPDX-License-Identifier: MIT
//
// Publishing freezes a draft (§2, §8 `POST .../publish`; it needs at least one
// installable artifact). The confirmation shows what will be frozen, and can optionally put the
// release on a channel straight away.
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../api/client'
import { useChannels, useInvalidateProduct } from '../api/queries'
import type { Release } from '../api/types'
import { bytes, shortSha } from '../lib/format'
import { compare } from '../lib/semver'
import { Dialog } from './Dialog'
import { ErrorAlert } from './States'
import { RequiresView } from './Requires'
import { Button, Field, Hint, Notice, controlClass } from './kit'
import { Checkbox } from '@/components/ui/checkbox'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

export function PublishDialog({
  product,
  release,
  onClose,
  onPublished,
}: {
  product: string
  release: Release
  onClose: () => void
  onPublished: (channel: string | null) => void
}) {
  const channels = useChannels(product)
  const invalidate = useInvalidateProduct()
  const [channel, setChannel] = useState('')
  const [ack, setAck] = useState(false)
  const [published, setPublished] = useState(false)
  const installable = release.artifacts.filter((a) => a.role === 'installable')
  const extras = release.artifacts.filter((a) => a.role !== 'installable')
  const current = channels.data?.find((c) => c.slug === channel)?.current?.version ?? null
  const downgrade = !!current && compare(release.version, current) < 0

  const m = useMutation({
    mutationFn: async () => {
      if (!published) {
        await api.publish(product, release.version)
        setPublished(true)
      }
      if (channel) await api.setChannelRelease(product, channel, release.version, downgrade && ack)
    },
    // Refetch before leaving, so the release page never sees the cached draft (which
    // would send a publisher straight back to the editor).
    onSuccess: async () => {
      await invalidate(product)
      onPublished(channel || null)
    },
    onError: () => invalidate(product),
  })

  const ready = installable.length > 0
  return (
    <Dialog
      title={`Publish ${release.version}?`}
      description="A published release is frozen: its files and requirements can’t change. Notes stay editable."
      onClose={onClose}
      busy={m.isPending}
      footer={
        <>
          <Button onClick={onClose} disabled={m.isPending}>
            Cancel
          </Button>
          <Button variant="primary" onClick={() => m.mutate()} disabled={!ready || (downgrade && !ack)} busy={m.isPending}>
            {published ? `Put on ${channel}` : channel ? `Publish and put on ${channel}` : 'Publish'}
          </Button>
        </>
      }
    >
      {!ready && (
        <Notice tone="danger" role="alert">
          <p className="m-0">Upload at least one installable file before publishing.</p>
        </Notice>
      )}
      <dl className="m-0 grid grid-cols-[minmax(6rem,auto)_1fr] gap-x-5 gap-y-2.5 rounded-lg border bg-surface-sunken px-4 py-3">
        <dt className="text-muted-foreground">Version</dt>
        <dd className="m-0 font-mono font-semibold">{release.version}</dd>
        <dt className="text-muted-foreground">Requires</dt>
        <dd className="m-0">
          <RequiresView requires={release.requires} />
        </dd>
        {installable.map((a) => (
          <InstallableRow key={a.name} platform={a.platform} name={a.name} size={a.size} sha={a.sha256} />
        ))}
        {extras.length > 0 && (
          <>
            <dt className="text-muted-foreground">Extra</dt>
            <dd className="m-0">{extras.map((a) => a.name).join(', ')}</dd>
          </>
        )}
      </dl>
      <Field label="After publishing" htmlFor="pub-channel">
        <NativeSelect
          id="pub-channel"
          className={controlClass}
          value={channel}
          onChange={(e) => {
            setChannel(e.target.value)
            setAck(false)
          }}
          disabled={published}
        >
          <NativeSelectOption value="">Don’t put it on a channel yet</NativeSelectOption>
          {channels.data?.map((c) => (
            <NativeSelectOption key={c.slug} value={c.slug}>
              Put on {c.name || c.slug}
              {c.current ? ` (now ${c.current.version})` : ' (empty)'}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </Field>
      {downgrade && (
        <Notice tone="warning" role="alert">
          <p className="m-0">
            {channel} serves <code>{current}</code>, which is newer than <code>{release.version}</code>.
          </p>
          <div className="flex items-center gap-2.5">
            <Checkbox id="pub-ack" checked={ack} onCheckedChange={(v) => setAck(v === true)} className="bg-input-background" />
            <label htmlFor="pub-ack" className="cursor-pointer font-medium">
              Allow the downgrade.
            </label>
          </div>
        </Notice>
      )}
      {published && m.error && <Hint>The release was published; putting it on {channel} failed. You can retry.</Hint>}
      <ErrorAlert error={m.error} />
    </Dialog>
  )
}

function InstallableRow({ platform, name, size, sha }: { platform: string; name: string; size: number; sha: string }) {
  return (
    <>
      <dt className="font-mono text-[0.8125rem] text-muted-foreground">{platform}</dt>
      <dd className="m-0 flex min-w-0 flex-col">
        <span className="break-all">
          {name} · {bytes(size)}
        </span>
        <span className="font-mono text-xs text-muted-foreground" title={sha}>
          sha256 {shortSha(sha)}
        </span>
      </dd>
    </>
  )
}
