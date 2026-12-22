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
import { Badge, Button, Field, Muted, Notice, controlClass } from './kit'
import { Textarea } from '@/components/ui/textarea'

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
          <Button variant="primary" onClick={onClose} data-autofocus>
            Done
          </Button>
        }
      >
        {fallbacks.length ? (
          <div className="flex flex-col gap-2" data-testid="yank-fallbacks">
            <p className="m-0 text-[0.8125rem] font-medium text-soft-foreground">Channels now serve</p>
            <ul className="m-0 flex list-none flex-col divide-y divide-border-subtle rounded-lg border p-0">
              {fallbacks.map((f) => (
                <li key={f.slug} className="flex flex-wrap items-center gap-2.5 px-3.5 py-2.5">
                  <Badge tone="primary">{f.slug}</Badge>
                  {f.current ? (
                    <span>
                      now serves <code className="font-mono">{describeChannel(f)}</code>
                    </span>
                  ) : (
                    <Muted>is now empty: no update is offered</Muted>
                  )}
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <Muted>It wasn’t current on any channel, so nothing else changed.</Muted>
        )}
      </Dialog>
    )
  }

  if (step === 'confirm') {
    return (
      <Dialog
        alert
        tone="danger"
        title={`Yank ${release.version}?`}
        description="This can’t be undone. The release stays in the history but is never served again."
        onClose={onClose}
        busy={m.isPending}
        footer={
          <>
            <Button onClick={() => setStep('reason')} disabled={m.isPending} data-autofocus>
              Back
            </Button>
            {needsBase(m.error) ? (
              <Button variant="danger-solid" onClick={() => m.mutate(true)} busy={m.isPending}>
                Roll the new release out to everyone instead
              </Button>
            ) : (
              <Button variant="danger-solid" onClick={() => m.mutate(false)} busy={m.isPending}>
                {`Yank ${release.version}`}
              </Button>
            )}
          </>
        }
      >
        <p className="m-0 text-soft-foreground">
          {affected.length
            ? `It will be removed from ${affected.join(', ')}. A channel it is rolling out on goes back to its base; a channel where it is the base falls back to the base before it, or becomes empty.`
            : 'It isn’t current on any channel.'}
        </p>
        <div className="rounded-lg border bg-surface-sunken px-3.5 py-2.5">
          <p className="m-0 text-xs font-medium text-muted-foreground">Reason</p>
          <p className="m-0 mt-0.5 whitespace-pre-wrap">{reason.trim()}</p>
        </div>
        {needsBase(m.error) ? (
          <Notice tone="warning" role="alert" testId="rollout-needs-base">
            <p className="m-0">
              <strong className="font-semibold">
                {release.version} is the only base under a rollout
                {rollingOver.length
                  ? ` (${rollingOver.map((c) => `${channelState(c).rolling} on ${c.slug} at ${c.rollout_percent} %`).join(', ')})`
                  : ''}
                .
              </strong>{' '}
              There is no earlier base to fall back to, so yanking it would leave the installs outside the rollout with nothing.
            </p>
            <p className="m-0">
              You can roll the new release out to everyone instead: it reaches 100 % and becomes the base, and {release.version} is yanked.
            </p>
            <p className="m-0 font-mono text-xs opacity-90">{(m.error as ApiError).message}</p>
          </Notice>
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
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={() => (reasonOk ? setStep('confirm') : setTouched(true))} aria-disabled={!reasonOk}>
            Continue
          </Button>
        </>
      }
    >
      <Field
        label="Reason (required)"
        htmlFor="yank-reason"
        hintId="yank-reason-hint"
        errorId="yank-reason-hint"
        hint={touched && !reasonOk ? undefined : 'Stored with the release and in the audit log.'}
        error={touched && !reasonOk ? 'Give a reason of at least 3 characters.' : undefined}
      >
        <Textarea
          id="yank-reason"
          className={controlClass}
          value={reason}
          rows={3}
          aria-invalid={touched && !reasonOk}
          aria-describedby="yank-reason-hint"
          placeholder="e.g. Crashes on start when offline"
          onChange={(e) => setReason(e.target.value)}
          onBlur={() => setTouched(true)}
        />
      </Field>
    </Dialog>
  )
}
