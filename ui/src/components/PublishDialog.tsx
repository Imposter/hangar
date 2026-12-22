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
import { IconAlert } from './Icons'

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
          <button className="btn" onClick={onClose} disabled={m.isPending}>
            Cancel
          </button>
          <button
            className="btn btn-primary"
            onClick={() => m.mutate()}
            disabled={!ready || m.isPending || (downgrade && !ack)}
          >
            {m.isPending ? 'Publishing…' : published ? `Put on ${channel}` : channel ? `Publish and put on ${channel}` : 'Publish'}
          </button>
        </>
      }
    >
      {!ready && (
        <div className="alert alert-error" role="alert">
          <IconAlert />
          <p>
            Upload at least one installable file before publishing.
          </p>
        </div>
      )}
      <dl className="meta">
        <dt>Version</dt>
        <dd className="mono">{release.version}</dd>
        <dt>Requires</dt>
        <dd>
          <RequiresView requires={release.requires} />
        </dd>
        {installable.map((a) => (
          <InstallableRow key={a.name} platform={a.platform} name={a.name} size={a.size} sha={a.sha256} />
        ))}
        {extras.length > 0 && (
          <>
            <dt>Extra</dt>
            <dd>{extras.map((a) => a.name).join(', ')}</dd>
          </>
        )}
      </dl>
      <div className="field">
        <label htmlFor="pub-channel">After publishing</label>
        <select
          id="pub-channel"
          className="select"
          value={channel}
          onChange={(e) => {
            setChannel(e.target.value)
            setAck(false)
          }}
          disabled={published}
        >
          <option value="">Don’t put it on a channel yet</option>
          {channels.data?.map((c) => (
            <option key={c.slug} value={c.slug}>
              Put on {c.name || c.slug}
              {c.current ? ` (now ${c.current.version})` : ' (empty)'}
            </option>
          ))}
        </select>
      </div>
      {downgrade && (
        <div className="alert alert-warning" role="alert">
          <IconAlert />
          <div className="stack-sm">
            <p>
              {channel} serves <code>{current}</code>, which is newer than <code>{release.version}</code>.
            </p>
            <label className="check">
              <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
              <span>Allow the downgrade.</span>
            </label>
          </div>
        </div>
      )}
      {published && m.error && (
        <p className="hint">The release was published; putting it on {channel} failed. You can retry.</p>
      )}
      <ErrorAlert error={m.error} />
    </Dialog>
  )
}

function InstallableRow({ platform, name, size, sha }: { platform: string; name: string; size: number; sha: string }) {
  return (
    <>
      <dt className="mono">{platform}</dt>
      <dd>
        {name} · {bytes(size)}
        <br />
        <span className="mono small muted" title={sha}>
          sha256 {shortSha(sha)}
        </span>
      </dd>
    </>
  )
}
