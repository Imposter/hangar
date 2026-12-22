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
import { Button, Field, Hint, Notice, controlClass } from './kit'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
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
          <Button onClick={p.onClose} disabled={m.isPending}>
            Cancel
          </Button>
          <Button variant={downgrade ? 'danger-solid' : 'primary'} onClick={submit} disabled={!canSubmit} busy={m.isPending}>
            {downgrade ? `Downgrade ${channel}` : `Put on ${channel || 'channel'}`}
          </Button>
        </>
      }
    >
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="Channel" htmlFor="cr-channel">
          <NativeSelect
            id="cr-channel"
            className={controlClass}
            value={channel}
            disabled={p.lockChannel}
            onChange={(e) => {
              setChannel(e.target.value)
              reset()
            }}
          >
            {p.channels.map((c) => (
              <NativeSelectOption key={c.slug} value={c.slug}>
                {c.name || c.slug}
                {c.current ? ` (${describeChannel(c)})` : ' (empty)'}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
        <Field label="Release" htmlFor="cr-version">
          {p.lockVersion ? (
            <Input id="cr-version" className={`${controlClass} font-mono`} value={version} readOnly />
          ) : (
            <NativeSelect
              id="cr-version"
              className={controlClass}
              value={version}
              onChange={(e) => {
                setVersion(e.target.value)
                reset()
              }}
            >
              <NativeSelectOption value="">{releases.isPending ? 'Loading…' : 'Choose a release'}</NativeSelectOption>
              {published.map((r) => (
                <NativeSelectOption key={r.version} value={r.version}>
                  {r.version}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          )}
        </Field>
      </div>

      <Field
        label="Rollout"
        htmlFor="cr-rollout"
        hint={
          rollout < 100 && !restage ? (
            <>
              The rest get {st.base ? <code className="font-mono">{st.base}</code> : 'nothing until it reaches them'}
              {st.rolling && st.rolling !== version ? (
                <>
                  ; this replaces <code className="font-mono">{st.rolling}</code>, which is rolling at {st.percent} %
                </>
              ) : null}
              . Raise it later from the channel card.
            </>
          ) : undefined
        }
      >
        <NativeSelect id="cr-rollout" className={controlClass} value={rollout} onChange={(e) => setRollout(Number(e.target.value))}>
          {STEPS.map((s) => (
            <NativeSelectOption key={s} value={s}>
              {s === 100 ? 'Everyone (100%)' : `${s}% of installs`}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </Field>

      {releases.error && !p.lockVersion && <ErrorAlert error={releases.error} />}
      {!p.lockVersion && releases.isSuccess && published.length === 0 && (
        <Hint>There are no published releases yet. Publish a draft first.</Hint>
      )}

      {same && <Hint>{channel} already serves {version}.</Hint>}
      {(restage || isFullyRolledOut(m.error)) && (
        <Notice tone="warning" role="alert" testId="fully-rolled-out">
          <p className="m-0">
            <strong className="font-semibold">{version} is already fully rolled out on {channel}.</strong> A base can’t be staged back below 100 %.
            {st.rolling ? ' Put it on for everyone to end the rollout, or' : ''} stage a different release instead.
          </p>
        </Notice>
      )}
      {current && version && !same && !restage && !downgrade && version !== current && (
        <Notice tone="info">
          <p className="m-0">
            {channel} moves from <code>{current}</code> to <code>{version}</code>. Installs on {channel} pick it up at their next check.
          </p>
        </Notice>
      )}

      {downgrade && (
        <Notice tone="warning" role="alert" testId="downgrade-warning">
          <p className="m-0">
            <strong className="font-semibold">This is a downgrade.</strong>{' '}
            {predicted && current ? (
              <>
                {channel} currently serves <code>{current}</code>; <code>{version}</code> is older.
              </>
            ) : (
              (m.error as ApiError | null)?.message
            )}{' '}
            Clients that already run a newer version may refuse it, and those that accept it will go back.
          </p>
          <div className="flex items-center gap-2.5">
            <Checkbox id="cr-ack" checked={ack} onCheckedChange={(v) => setAck(v === true)} className="bg-input-background" />
            <label htmlFor="cr-ack" className="cursor-pointer font-medium">
              I understand. Allow the downgrade.
            </label>
          </div>
        </Notice>
      )}

      {showError && <ErrorAlert error={m.error} />}
    </Dialog>
  )
}
