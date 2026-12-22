// SPDX-License-Identifier: MIT
//
// §13.6 Install page: its fields, the editable channel override and pin, its reported
// facts, and its check-in and report history.
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { History as HistoryIcon, Save, Trash2 } from 'lucide-react'
import { api } from '../api/client'
import { useChannels, useInstall, useInvalidateProduct, useReleases } from '../api/queries'
import type { Install } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Dialog } from '../components/Dialog'
import { ErrorAlert, ErrorState } from '../components/States'
import { Badge, Button, EmptyState, Facts, Field, Mono, Muted, Notice, PageHeader, Panel, controlClass } from '../components/kit'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '../components/Toasts'
import { dateTime, relative } from '../lib/format'
import { ChannelCell, ResultBadge, updatePending } from './Installs'

export function InstallPage() {
  const { product = '', id = '' } = useParams()
  const q = useInstall(product, id)
  if (q.isPending) {
    return (
      <div className="flex flex-col gap-6" aria-busy="true" aria-label="Loading install">
        <Skeleton className="h-8 w-1/3" />
        <div className="flex flex-col gap-3 rounded-xl border bg-card p-5 shadow-panel">
          <Skeleton className="h-3.5 w-4/5" />
          <Skeleton className="h-3.5 w-3/5" />
        </div>
      </div>
    )
  }
  if (q.error) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  return <InstallView key={q.data.install_id} product={product} install={q.data} />
}

function InstallView({ product, install: i }: { product: string; install: Install }) {
  const me = useMe()
  const toast = useToast()
  const nav = useNavigate()
  const invalidate = useInvalidateProduct()
  const channels = useChannels(product)
  const releases = useReleases(product, 'published')
  const published = (releases.data?.pages.flatMap((p) => p.items) ?? []).filter((r) => r.state === 'published')
  const publisher = can.publish(me)
  const admin = can.admin(me)
  const base = `/p/${encodeURIComponent(product)}`

  const [name, setName] = useState(i.name)
  const [tags, setTags] = useState(i.tags.join(', '))
  const [assigned, setAssigned] = useState(i.assigned_channel ?? '')
  const [pinned, setPinned] = useState(i.pinned_version ?? '')
  const [forget, setForget] = useState(false)
  const tagList = tags.split(/[\s,]+/).map((t) => t.trim()).filter(Boolean)
  const dirty =
    name !== i.name ||
    tagList.join(',') !== i.tags.join(',') ||
    assigned !== (i.assigned_channel ?? '') ||
    pinned !== (i.pinned_version ?? '')

  const save = useMutation({
    mutationFn: () =>
      api.updateInstall(product, i.install_id, {
        name: name.trim(),
        tags: tagList,
        assigned_channel: assigned || null,
        pinned_version: pinned || null,
      }),
    onSuccess: () => {
      void invalidate(product)
      toast('Saved.')
    },
  })
  const del = useMutation({
    mutationFn: () => api.deleteInstall(product, i.install_id),
    onSuccess: () => {
      void invalidate(product)
      toast('Install forgotten. It registers again on its next check.')
      nav(`${base}/installs`)
    },
  })
  const facts = Object.entries(i.facts)

  return (
    <>
      <PageHeader
        title={i.name || <span className="font-mono">{i.install_id}</span>}
        subtitle={i.name ? <Mono>{i.install_id}</Mono> : undefined}
        badges={updatePending(i) ? <Badge tone="warning">update pending</Badge> : undefined}
        actions={
          admin && (
            <Button variant="danger" icon={Trash2} onClick={() => setForget(true)}>
              Forget install
            </Button>
          )
        }
      />

      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="flex min-w-0 flex-col gap-6">
          <Panel title="Update state">
            <Facts
              items={[
                {
                  label: 'Runs',
                  value: (
                    <span className="inline-flex flex-wrap items-center gap-1.5">
                      <Mono>{i.version ?? 'unknown'}</Mono>
                      {updatePending(i) && <Badge tone="warning">update pending</Badge>}
                    </span>
                  ),
                },
                {
                  label: 'Should run',
                  value: (
                    <>
                      {i.effective_version ? <Mono>{i.effective_version}</Mono> : <Muted>nothing offered</Muted>}
                      {i.in_rollout === false && <Muted className="text-[0.8125rem]"> (outside the current rollout)</Muted>}
                    </>
                  ),
                },
                { label: 'Channel', value: <ChannelCell i={i} /> },
                { label: 'Asked for', value: i.requested_channel ?? <Muted>no channel (gets the default)</Muted> },
                {
                  label: 'Last result',
                  value: (
                    <>
                      <ResultBadge result={i.last_result} />
                      {i.last_result_version && <Muted className="text-[0.8125rem]"> on {i.last_result_version}</Muted>}
                      {i.last_result_at && <Muted className="text-[0.8125rem]"> · {relative(i.last_result_at)}</Muted>}
                    </>
                  ),
                },
              ]}
            />
            {i.pin_invalid && (
              <Notice tone="danger">
                <p className="m-0">
                  The pin <code>{i.pinned_version}</code> is not a published release, so it is ignored and the channel decides.
                </p>
              </Notice>
            )}
          </Panel>

          <Panel title="Override and pin" note={!publisher ? 'Publishers can change these.' : undefined}>
            <form
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault()
                save.mutate()
              }}
            >
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="Channel override" htmlFor="i-assigned">
                  <NativeSelect id="i-assigned" className={controlClass} value={assigned} disabled={!publisher} onChange={(e) => setAssigned(e.target.value)}>
                    <NativeSelectOption value="">None: use the channel it asks for</NativeSelectOption>
                    {(channels.data ?? []).map((c) => (
                      <NativeSelectOption key={c.slug} value={c.slug}>
                        {c.name || c.slug}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="Pin to version" htmlFor="i-pinned" hint="Held at this release, even an older one, until cleared.">
                  <NativeSelect id="i-pinned" className={controlClass} value={pinned} disabled={!publisher} onChange={(e) => setPinned(e.target.value)}>
                    <NativeSelectOption value="">Not pinned</NativeSelectOption>
                    {[...new Set([...(i.pinned_version ? [i.pinned_version] : []), ...published.map((r) => r.version)])].map((v) => (
                      <NativeSelectOption key={v} value={v}>
                        {v}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="Name" htmlFor="i-name">
                  <Input id="i-name" className={controlClass} value={name} readOnly={!publisher} onChange={(e) => setName(e.target.value)} />
                </Field>
                <Field label="Tags" htmlFor="i-tags">
                  <Input
                    id="i-tags"
                    className={controlClass}
                    value={tags}
                    readOnly={!publisher}
                    placeholder="lab, early-access"
                    onChange={(e) => setTags(e.target.value)}
                  />
                </Field>
              </div>
              <ErrorAlert error={save.error} />
              {publisher && (
                <div className="flex flex-wrap items-center justify-end gap-3 border-t border-border-subtle pt-4">
                  {dirty && <Muted className="text-[0.8125rem]">Unsaved changes</Muted>}
                  <Button variant="primary" type="submit" icon={Save} disabled={!dirty} busy={save.isPending}>
                    Save
                  </Button>
                </div>
              )}
            </form>
          </Panel>

          <Panel title="History" flush>
            {i.history.length ? (
              <ol className="m-0 flex list-none flex-col p-0">
                {i.history.map((h, n) => (
                  <li
                    key={`${h.at}-${n}`}
                    className="relative flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 border-t border-border-subtle py-3 ps-9 pe-4 first:border-t-0"
                  >
                    <span
                      className="absolute start-4 top-[1.15rem] size-2 rounded-full bg-muted-foreground ring-4 ring-neutral data-[kind=report]:bg-primary data-[kind=report]:ring-bg-accent"
                      data-kind={h.kind}
                      aria-hidden="true"
                    />
                    <span className="flex min-w-0 flex-col gap-0.5">
                      <span className="flex flex-wrap items-center gap-1.5">
                        {h.kind === 'report' ? (
                          <>
                            Reported <ResultBadge result={(h.result as never) ?? 'none'} />
                            {h.version && <Mono>{h.version}</Mono>}
                          </>
                        ) : (
                          <>
                            Checked for updates
                            {h.version && (
                              <Muted>
                                running <code className="font-mono">{h.version}</code>
                              </Muted>
                            )}
                            {h.channel && <Badge tone="primary">{h.channel}</Badge>}
                          </>
                        )}
                      </span>
                      {h.detail && <span className="text-[0.8125rem] text-soft-foreground">{h.detail}</span>}
                    </span>
                    <span className="text-[0.8125rem] text-muted-foreground" title={dateTime(h.at)}>
                      {relative(h.at)}
                    </span>
                  </li>
                ))}
              </ol>
            ) : (
              <EmptyState icon={HistoryIcon} dashed={false} title="No history yet" />
            )}
          </Panel>
        </div>

        <aside className="flex flex-col gap-6">
          <Panel title="Details" label="Details">
            <Facts
              items={[
                { label: 'Platform', value: i.platform, mono: true },
                { label: 'First seen', value: <span title={dateTime(i.first_seen)}>{relative(i.first_seen)}</span> },
                { label: 'Last seen', value: <span title={dateTime(i.last_seen)}>{relative(i.last_seen)}</span> },
                { label: 'Last address', value: i.last_ip, mono: true },
              ]}
            />
          </Panel>
          <Panel title="Facts">
            {facts.length ? (
              <Facts testId="facts" items={facts.map(([k, v]) => ({ label: <Mono>{k}</Mono>, value: v, mono: true }))} />
            ) : (
              <p className="m-0 text-[0.8125rem] text-muted-foreground">
                It hasn’t reported any. Clients send facts as <code className="font-mono">req.&lt;key&gt;=&lt;value&gt;</code>.
              </p>
            )}
          </Panel>
        </aside>
      </div>

      {forget && (
        <Dialog
          alert
          tone="danger"
          title="Forget this install?"
          description="Its record and history are deleted. If it checks again, it registers as new."
          onClose={() => setForget(false)}
          busy={del.isPending}
          footer={
            <>
              <Button onClick={() => setForget(false)} disabled={del.isPending} data-autofocus>
                Cancel
              </Button>
              <Button variant="danger-solid" onClick={() => del.mutate()} busy={del.isPending}>
                Forget install
              </Button>
            </>
          }
        >
          {del.error ? <ErrorAlert error={del.error} /> : null}
        </Dialog>
      )}
    </>
  )
}
