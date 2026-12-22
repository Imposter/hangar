// SPDX-License-Identifier: MIT
//
// Yanking withdraws a published release (§8 `POST .../yank {reason, promote_rolling?}`,
// §13.3). A yanked rolling release ends its rollout; a yanked base falls back to the
// channel's most recent earlier base, or the channel empties. If it is the only base under
// a rollout, the server refuses (409 `rollout_needs_base`); the dialog explains and offers
// to roll the new release out to everyone instead (`promote_rolling: true`).
// Two steps: a required reason, then a confirmation that names the channels affected.
// Afterwards the dialog shows what each channel serves now, read back from the server.
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { api, ApiError } from '../api/client'
import { useChannels, useInvalidateProduct } from '../api/queries'
import type { Channel, Release } from '../api/types'
import { channelState, describeChannel } from './Rollout'
import { Dialog } from './Dialog'
import { ErrorAlert } from './States'
import { IconAlert } from './Icons'

const needsBase = (e: unknown) => e instanceof ApiError && e.status === 409 && e.code === 'rollout_needs_base'

export function YankDialog({ product, release, onClose }: { product: string; release: Release; onClose: () => void }) {
  const [step, setStep] = useState<'reason' | 'confirm' | 'done'>('reason')
  const [reason, setReason] = useState('')
  const [touched, setTouched] = useState(false)
  const [fallbacks, setFallbacks] = useState<Channel[]>([])
  const invalidate = useInvalidateProduct()
  const channels = useChannels(product)
  // The release's own list names channels where it is current; a base under a rollout
  // counts too, since yanking it moves that channel's base.
  const affected = [
    ...new Set([
      ...release.channels,
      ...(channels.data ?? []).filter((c) => channelState(c).base === release.version).map((c) => c.slug),
    ]),
  ]
  const rollingOver = (channels.data ?? []).filter((c) => {
    const s = channelState(c)
    return s.rolling && s.base === release.version
  })

  const m = useMutation({
    mutationFn: async (promoteRolling: boolean) => {
      await api.yank(product, release.version, reason.trim(), promoteRolling)
      // Read back where each affected channel landed.
      const chans = affected.length ? await api.channels(product) : []
      return affected.map((slug) => chans.find((c) => c.slug === slug)).filter((c): c is Channel => !!c)
    },
    onSuccess: (f) => {
      setFallbacks(f)
      setStep('done')
      void invalidate(product)
    },
  })

  const reasonOk = reason.trim().length >= 3

  if (step === 'done') {
    return (
      <Dialog
        title={`${release.version} was yanked`}
        description="It is no longer offered to anyone, and its downloads now answer 410 Gone."
        onClose={onClose}
        footer={
          <button className="btn btn-primary" onClick={onClose} data-autofocus>
            Done
          </button>
        }
      >
        {fallbacks.length ? (
          <div className="stack-sm" data-testid="yank-fallbacks">
            <p className="label">Channels now serve</p>
            <ul className="artifacts panel">
              {fallbacks.map((f) => (
                <li key={f.slug}>
                  <div className="artifact-line">
                    <span className="badge badge-primary">{f.slug}</span>
                    {f.current ? (
                      <span>
                        now serves <code>{describeChannel(f)}</code>
                      </span>
                    ) : (
                      <span className="muted">is now empty: no update is offered</span>
                    )}
                  </div>
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="muted">It wasn’t current on any channel, so nothing else changed.</p>
        )}
      </Dialog>
    )
  }

  if (step === 'confirm') {
    return (
      <Dialog
        title={`Yank ${release.version}?`}
        onClose={onClose}
        busy={m.isPending}
        footer={
          <>
            <button className="btn" onClick={() => setStep('reason')} disabled={m.isPending}>
              Back
            </button>
            {needsBase(m.error) ? (
              <button className="btn btn-danger" onClick={() => m.mutate(true)} disabled={m.isPending} data-autofocus>
                {m.isPending ? 'Yanking…' : 'Roll the new release out to everyone instead'}
              </button>
            ) : (
              <button className="btn btn-danger" onClick={() => m.mutate(false)} disabled={m.isPending} data-autofocus>
                {m.isPending ? 'Yanking…' : `Yank ${release.version}`}
              </button>
            )}
          </>
        }
      >
        <div className="alert alert-warning">
          <IconAlert />
          <div className="stack-sm">
            <p>
              <strong>This can’t be undone.</strong> The release stays in the history but is never served again.
            </p>
            {affected.length ? (
              <p>
                It will be removed from {affected.join(', ')}. A channel it is rolling out on goes back to its base; a
                channel where it is the base falls back to the base before it, or becomes empty.
              </p>
            ) : (
              <p>It isn’t current on any channel.</p>
            )}
          </div>
        </div>
        <div>
          <p className="label">Reason</p>
          <p className="soft">{reason.trim()}</p>
        </div>
        {needsBase(m.error) ? (
          <div className="alert alert-warning" role="alert" data-testid="rollout-needs-base">
            <IconAlert />
            <div className="stack-sm">
              <p>
                <strong>
                  {release.version} is the only base under a rollout
                  {rollingOver.length
                    ? ` (${rollingOver.map((c) => `${channelState(c).rolling} on ${c.slug} at ${c.rollout_percent} %`).join(', ')})`
                    : ''}
                  .
                </strong>{' '}
                There is no earlier base to fall back to, so yanking it would leave the installs outside the rollout with
                nothing.
              </p>
              <p>
                You can roll the new release out to everyone instead: it reaches 100 % and becomes the base, and{' '}
                {release.version} is yanked.
              </p>
              <p className="small muted">{(m.error as ApiError).message}</p>
            </div>
          </div>
        ) : (
          <ErrorAlert error={m.error} />
        )}
      </Dialog>
    )
  }

  return (
    <Dialog
      title={`Yank ${release.version}`}
      description="Withdraw a bad release. Say why, for the audit log and for the people who see it later."
      onClose={onClose}
      footer={
        <>
          <button className="btn" onClick={onClose}>
            Cancel
          </button>
          <button
            className="btn btn-danger"
            onClick={() => (reasonOk ? setStep('confirm') : setTouched(true))}
            aria-disabled={!reasonOk}
          >
            Continue
          </button>
        </>
      }
    >
      <div className="field">
        <label htmlFor="yank-reason">Reason (required)</label>
        <textarea
          id="yank-reason"
          className="textarea"
          value={reason}
          rows={3}
          aria-invalid={touched && !reasonOk}
          aria-describedby="yank-reason-hint"
          placeholder="e.g. Bricks rev A boards when Wi-Fi is off"
          onChange={(e) => setReason(e.target.value)}
          onBlur={() => setTouched(true)}
        />
        {touched && !reasonOk ? (
          <span id="yank-reason-hint" className="field-error">
            Give a reason of at least 3 characters.
          </span>
        ) : (
          <span id="yank-reason-hint" className="hint">
            Stored with the release and in the audit log.
          </span>
        )}
      </div>
    </Dialog>
  )
}
