// SPDX-License-Identifier: MIT
//
// §13.3 staged rollouts. A channel is a base (the last release that reached 100 %) plus,
// during a rollout, one rolling release offered to a share of installs; the rest get the
// base. The slider snaps to 1, 5, 10, 25, 50 and 100 %; raising it never drops an install
// that was already in, and at 100 % the rolling release becomes the base. A base can't be
// staged back down (409 `fully_rolled_out`), so the slider is off when nothing is rolling.
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../api/client'
import { useInvalidateProduct } from '../api/queries'
import type { Channel } from '../api/types'
import { ApiError } from '../api/client'
import { ErrorAlert } from './States'
import { IconAlert } from './Icons'

export const STEPS = [1, 5, 10, 25, 50, 100] as const

export interface ChannelState {
  base: string | null
  rolling: string | null
  percent: number
}

/**
 * The server sends `current` (the newest release on the channel), `rollout_percent` and
 * `previous_version`: below 100 % `current` is rolling and `previous_version` the base;
 * at 100 % `current` is the base and `previous_version` is null.
 */
export function channelState(c: Channel): ChannelState {
  const rolling = c.current && c.rollout_percent < 100 ? c.current.version : null
  return { base: rolling ? (c.previous_version ?? null) : (c.current?.version ?? null), rolling, percent: c.rollout_percent }
}

/** "base 0.2.0, rolling 0.3.0 at 25 %", "0.2.0", or "empty". */
export function describeChannel(c: Channel): string {
  const s = channelState(c)
  if (s.rolling) return `${s.base ? `base ${s.base}` : 'no base'}, rolling ${s.rolling} at ${s.percent} %`
  return s.base ?? 'empty'
}

export const isFullyRolledOut = (e: unknown) => e instanceof ApiError && e.status === 409 && e.code === 'fully_rolled_out'

export function nearestStep(p: number): number {
  let best = 0
  STEPS.forEach((s, i) => {
    if (Math.abs(s - p) < Math.abs(STEPS[best]! - p)) best = i
  })
  return best
}

export function Adoption({ channel: c }: { channel: Channel }) {
  if (!c.adoption || !c.current) return null
  const { total, current } = c.adoption
  const pct = total ? Math.round((current / total) * 100) : 0
  return (
    <div className="adoption" data-testid={`adoption-${c.slug}`}>
      <div className="bar" role="meter" aria-valuemin={0} aria-valuemax={total} aria-valuenow={current} aria-label={`Installs on ${c.current.version}`}>
        <span style={{ width: `${pct}%` }} />
      </div>
      <span className="muted small">
        {total ? `${current} of ${total} installs on ${c.current.version} (${pct}%)` : 'No installs on this channel yet'}
      </span>
    </div>
  )
}

export function RolloutControl({ product, channel: c, canEdit }: { product: string; channel: Channel; canEdit: boolean }) {
  const invalidate = useInvalidateProduct()
  const [idx, setIdx] = useState<number | null>(null)
  const st = channelState(c)
  const shown = idx ?? nearestStep(c.rollout_percent)
  const value = STEPS[shown]!
  const changed = idx !== null && value !== c.rollout_percent
  const m = useMutation({
    mutationFn: () => api.setRollout(product, c.slug, value),
    onSuccess: async () => {
      await invalidate(product)
      setIdx(null)
    },
  })
  if (!c.current) return null
  const label = `Rollout of ${c.current.version} on ${c.slug}`
  // Nothing rolling: the release is the base and can't be staged back below 100 %.
  const full = !st.rolling
  return (
    <div className="rollout">
      <div className="row" style={{ justifyContent: 'space-between' }}>
        <span className="small soft">Rollout</span>
        <span className="small" data-testid={`rollout-${c.slug}`}>
          <strong>{changed ? value : c.rollout_percent}%</strong>
          {full ? (
            <span className="muted"> · fully rolled out</span>
          ) : (
            !changed && <span className="muted"> · others get {st.base ?? 'nothing yet'}</span>
          )}
        </span>
      </div>
      {canEdit ? (
        <>
          <input
            type="range"
            min={0}
            max={STEPS.length - 1}
            step={1}
            value={shown}
            aria-label={label}
            aria-valuetext={`${value}%`}
            aria-describedby={full ? `full-${c.slug}` : undefined}
            list={`steps-${c.slug}`}
            onChange={(e) => setIdx(Number(e.target.value))}
            disabled={m.isPending || full}
          />
          <div className="steps small muted" aria-hidden="true">
            {STEPS.map((s) => (
              <span key={s}>{s}</span>
            ))}
          </div>
          {full && (
            <span className="hint" id={`full-${c.slug}`}>
              {c.current.version} reached everyone, so it is the base. To stage a release, put another one on with a lower
              rollout.
            </span>
          )}
          {changed && (
            <div className="row">
              <button className="btn btn-sm btn-primary" onClick={() => m.mutate()} disabled={m.isPending}>
                {m.isPending ? 'Saving…' : `Set to ${value}%`}
              </button>
              <button className="btn btn-sm btn-ghost" onClick={() => (setIdx(null), m.reset())} disabled={m.isPending}>
                Cancel
              </button>
            </div>
          )}
          {changed && value === 100 && (
            <span className="hint">At 100 % it becomes the base, and can’t be staged back down.</span>
          )}
          {changed && value < c.rollout_percent && (
            <span className="hint">Lowering it won’t take the release back from installs that already have it.</span>
          )}
          {isFullyRolledOut(m.error) ? (
            <div className="alert alert-warning" role="alert" data-testid={`fully-rolled-out-${c.slug}`}>
              <IconAlert />
              <div className="stack-sm">
                <p>
                  <strong>{c.current.version} is already fully rolled out.</strong> A base can’t be staged back down; put
                  another release on with a lower rollout instead.
                </p>
                <p className="small muted">{(m.error as ApiError).message}</p>
              </div>
            </div>
          ) : (
            <ErrorAlert error={m.error} />
          )}
        </>
      ) : (
        <div className="bar thin" aria-hidden="true">
          <span style={{ width: `${c.rollout_percent}%` }} />
        </div>
      )}
    </div>
  )
}
