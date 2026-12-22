// SPDX-License-Identifier: MIT
//
// One dialog for the three ways a release becomes current on a channel (§8
// `PUT /products/{p}/channels/{c}/release`):
//  - "Promote": a channel's current version onto another channel (version fixed);
//  - "Change": pick which release a channel serves (channel fixed);
//  - "Put on channel…" from a release page (version fixed).
// Moving a channel to an older version is a downgrade: the dialog warns and needs an
// explicit acknowledgement, which sends `allow_downgrade: true`. If the server refuses a
// downgrade the UI did not predict, the same warning appears from its answer.
// §13.3: below 100 % the release rolls out over the channel's base; while one is rolling a
// new one replaces it and the base stays. The base itself can't be staged back down.
import { useState } from 'react'
import { ApiError } from '../api/client'
import { useReleases, useSetChannelRelease } from '../api/queries'
import type { Channel } from '../api/types'
import { compare } from '../lib/semver'
import { Dialog } from './Dialog'
import { ErrorAlert } from './States'
import { IconAlert } from './Icons'
import { channelState, describeChannel, isFullyRolledOut, STEPS } from './Rollout'

export interface ChannelReleaseDialogProps {
  product: string
  channels: Channel[]
  title: string
  description?: string
  channel?: string
  version?: string
  lockChannel?: boolean
  lockVersion?: boolean
  onClose: () => void
  onDone?: (channel: string, version: string) => void
}

export function isDowngradeError(e: unknown): boolean {
  if (!(e instanceof ApiError)) return false
  return e.status === 409 && /downgrade/i.test(`${e.code} ${e.message}`)
}

export function ChannelReleaseDialog(p: ChannelReleaseDialogProps) {
  const [channel, setChannel] = useState(p.channel ?? p.channels[0]?.slug ?? '')
  const [version, setVersion] = useState(p.version ?? '')
  const [ack, setAck] = useState(false)
  const [rollout, setRollout] = useState(100)
  const [serverDowngrade, setServerDowngrade] = useState(false)
  const m = useSetChannelRelease(p.product)
  const releases = useReleases(p.product, 'published')
  const published = (releases.data?.pages.flatMap((pg) => pg.items) ?? []).filter((r) => r.state === 'published')

  const ch = p.channels.find((c) => c.slug === channel)
  const current = ch?.current?.version ?? null
  const st = ch ? channelState(ch) : { base: null, rolling: null, percent: 100 }
  const predicted = !!current && !!version && compare(version, current) < 0
  const downgrade = predicted || serverDowngrade
  // The release already on the channel: only a change of percent means anything.
  const same = !!current && current === version && rollout === st.percent
  const restage = !!version && version === st.base && rollout < 100
  const canSubmit = !!channel && !!version && !same && !restage && (!downgrade || ack) && !m.isPending

  const reset = () => {
    setAck(false)
    setServerDowngrade(false)
    m.reset()
  }

  async function submit() {
    try {
      await m.mutateAsync({ channel, version, allowDowngrade: downgrade && ack, rollout })
      p.onDone?.(channel, version)
      p.onClose()
    } catch (e) {
      if (isDowngradeError(e) && !ack) setServerDowngrade(true)
    }
  }

  const showError = m.error && !(isDowngradeError(m.error) && serverDowngrade && !ack) && !isFullyRolledOut(m.error)

  return (
    <Dialog
      title={p.title}
      description={p.description}
      onClose={p.onClose}
      busy={m.isPending}
      footer={
        <>
          <button className="btn" onClick={p.onClose} disabled={m.isPending}>
            Cancel
          </button>
          <button className={`btn ${downgrade ? 'btn-danger' : 'btn-primary'}`} onClick={submit} disabled={!canSubmit}>
            {m.isPending ? 'Saving…' : downgrade ? `Downgrade ${channel}` : `Put on ${channel || 'channel'}`}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <div className="field">
          <label htmlFor="cr-channel">Channel</label>
          <select
            id="cr-channel"
            className="select"
            value={channel}
            disabled={p.lockChannel}
            onChange={(e) => {
              setChannel(e.target.value)
              reset()
            }}
          >
            {p.channels.map((c) => (
              <option key={c.slug} value={c.slug}>
                {c.name || c.slug}
                {c.current ? ` (${describeChannel(c)})` : ' (empty)'}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <label htmlFor="cr-version">Release</label>
          {p.lockVersion ? (
            <input id="cr-version" className="input mono" value={version} readOnly />
          ) : (
            <select
              id="cr-version"
              className="select"
              value={version}
              onChange={(e) => {
                setVersion(e.target.value)
                reset()
              }}
            >
              <option value="">{releases.isPending ? 'Loading…' : 'Choose a release'}</option>
              {published.map((r) => (
                <option key={r.version} value={r.version}>
                  {r.version}
                </option>
              ))}
            </select>
          )}
        </div>
      </div>

      <div className="field">
        <label htmlFor="cr-rollout">Rollout</label>
        <select id="cr-rollout" className="select" value={rollout} onChange={(e) => setRollout(Number(e.target.value))}>
          {STEPS.map((s) => (
            <option key={s} value={s}>
              {s === 100 ? 'Everyone (100%)' : `${s}% of installs`}
            </option>
          ))}
        </select>
        {rollout < 100 && !restage && (
          <span className="hint">
            The rest get {st.base ? <code>{st.base}</code> : 'nothing until it reaches them'}
            {st.rolling && st.rolling !== version ? (
              <>
                ; this replaces <code>{st.rolling}</code>, which is rolling at {st.percent} %
              </>
            ) : null}
            . Raise it later from the channel strip.
          </span>
        )}
      </div>

      {releases.error && !p.lockVersion && <ErrorAlert error={releases.error} />}
      {!p.lockVersion && releases.isSuccess && published.length === 0 && (
        <p className="hint">There are no published releases yet. Publish a draft first.</p>
      )}

      {same && <p className="hint">{channel} already serves {version}.</p>}
      {(restage || isFullyRolledOut(m.error)) && (
        <div className="alert alert-warning" role="alert" data-testid="fully-rolled-out">
          <IconAlert />
          <p>
            <strong>{version} is already fully rolled out on {channel}.</strong> A base can’t be staged back below 100 %.
            {st.rolling ? ' Put it on for everyone to end the rollout, or' : ''} stage a different release instead.
          </p>
        </div>
      )}
      {current && version && !same && !restage && !downgrade && version !== current && (
        <p className="hint">
          {channel} moves from <code>{current}</code> to <code>{version}</code>. Installs on {channel} pick it up at
          their next check.
        </p>
      )}

      {downgrade && (
        <div className="alert alert-warning" role="alert" data-testid="downgrade-warning">
          <IconAlert />
          <div className="stack-sm">
            <p>
              <strong>This is a downgrade.</strong>{' '}
              {predicted && current ? (
                <>
                  {channel} currently serves <code>{current}</code>; <code>{version}</code> is older.
                </>
              ) : (
                (m.error as ApiError | null)?.message
              )}{' '}
              Clients that already run a newer version may refuse it, and those that accept it will go back.
            </p>
            <label className="check">
              <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
              <span>I understand. Allow the downgrade.</span>
            </label>
          </div>
        </div>
      )}

      {showError && <ErrorAlert error={m.error} />}
    </Dialog>
  )
}
