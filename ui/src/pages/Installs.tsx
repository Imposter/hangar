// SPDX-License-Identifier: MIT
//
// §13.6 Installs page: every running copy of the product that identifies itself, with its
// effective channel and release (§13.2, computed by the server), filters, and bulk
// actions for publishers.
import { useMutation } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { ArrowRightLeft, MonitorSmartphone, Pin, Search, Tag, X, Undo2 } from 'lucide-react'
import { api } from '../api/client'
import { useChannels, useInstalls, useInvalidateProduct, usePlatforms, useReleases } from '../api/queries'
import type { BulkSet, Install, InstallFilters, InstallResult } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Dialog } from '../components/Dialog'
import { ErrorAlert, ErrorState, LoadingRows } from '../components/States'
import { DataTable, Row, Td, Th } from '../components/DataTable'
import { Badge, Button, EmptyState, Field, Hint, Mono, Muted, PageHeader, Panel, controlClass } from '../components/kit'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { useToast } from '../components/Toasts'
import { dateTime, relative } from '../lib/format'
import { compare } from '../lib/semver'

const FILTER_KEYS = ['q', 'channel', 'version', 'platform', 'tag', 'seen_within'] as const

export function ResultBadge({ result }: { result: InstallResult }) {
  if (result === 'none') return <Muted>—</Muted>
  const tone = result === 'ok' ? 'success' : result === 'failed' ? 'danger' : 'warning'
  const label = result === 'ok' ? 'OK' : result === 'failed' ? 'Failed' : 'Rolled back'
  return <Badge tone={tone}>{label}</Badge>
}

/**
 * §13.6 "update pending": the install is behind the release it should run. A valid pin
 * counts whenever the install differs from it, since a pin may be an intentional
 * downgrade; an install ahead of its channel (outside a rollout, say) is not pending.
 */
export function updatePending(i: Install): boolean {
  if (i.update_pending !== undefined) return i.update_pending
  if (!i.effective_version) return false
  if (!i.version) return true
  if (i.pinned_version && !i.pin_invalid) return i.version !== i.effective_version
  return compare(i.effective_version, i.version) > 0
}

export function ChannelCell({ i }: { i: Install }) {
  return (
    <span className="inline-flex flex-wrap gap-1">
      <Badge tone="primary">{i.effective_channel ?? '—'}</Badge>
      {i.assigned_channel && (
        <Badge tone="info" title={`Assigned by an admin; it asked for ${i.requested_channel ?? 'nothing'}`}>
          override
        </Badge>
      )}
      {i.pinned_version && (
        <Badge
          tone={i.pin_invalid ? 'danger' : 'warning'}
          title={i.pin_invalid ? 'The pinned release is not published or was yanked' : `Held at ${i.pinned_version}`}
        >
          {i.pin_invalid ? 'pin invalid' : `pinned ${i.pinned_version}`}
        </Badge>
      )}
    </span>
  )
}

export function Installs() {
  const { product = '' } = useParams()
  const me = useMe()
  const [params, setParams] = useSearchParams()
  const filters: InstallFilters = useMemo(() => {
    const f: InstallFilters = {}
    for (const k of FILTER_KEYS) {
      const v = params.get(k)
      if (v) f[k] = v
    }
    return f
  }, [params])
  const setFilter = (k: (typeof FILTER_KEYS)[number], v: string) => {
    const next = new URLSearchParams(params)
    if (v) next.set(k, v)
    else next.delete(k)
    setParams(next, { replace: true })
  }
  const q = useInstalls(product, filters)
  const channels = useChannels(product)
  const platforms = usePlatforms(product)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [bulk, setBulk] = useState<'channel' | 'pin' | 'clear' | 'tag' | null>(null)
  const nav = useNavigate()
  const publisher = can.publish(me)
  const list = q.data?.pages.flatMap((p) => p.items) ?? []
  const allTags = [...new Set(list.flatMap((i) => i.tags))].sort()
  const versions = [...new Set(list.map((i) => i.version).filter(Boolean) as string[])]
  const base = `/p/${encodeURIComponent(product)}`
  const active = Object.keys(filters).length > 0
  const allSelected = list.length > 0 && list.every((i) => selected.has(i.install_id))
  const toggle = (id: string) =>
    setSelected((s) => {
      const n = new Set(s)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })

  return (
    <>
      <PageHeader title="Installs" subtitle="Running copies that check for updates with an install ID." />

      <div className="flex flex-wrap items-center gap-2.5" role="search">
        <div className="relative flex-[1_0_100%] md:flex-[0_1_16rem]">
          <label className="sr-only" htmlFor="f-q">
            Search
          </label>
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input
            id="f-q"
            className={`${controlClass} ps-9`}
            type="search"
            placeholder="Search name or ID"
            defaultValue={filters.q ?? ''}
            onChange={(e) => setFilter('q', e.target.value.trim())}
          />
        </div>
        <FilterSelect id="f-channel" label="Channel" value={filters.channel} onChange={(v) => setFilter('channel', v)}
          options={(channels.data ?? []).map((c) => [c.slug, c.name || c.slug])} all="All channels" />
        <FilterSelect id="f-platform" label="Platform" value={filters.platform} onChange={(v) => setFilter('platform', v)}
          options={(platforms.data ?? []).map((p) => [p.slug, p.slug])} all="All platforms" />
        <FilterSelect id="f-version" label="Version" value={filters.version} onChange={(v) => setFilter('version', v)}
          options={[...new Set([...(filters.version ? [filters.version] : []), ...versions])].map((v) => [v, v])} all="All versions" />
        <FilterSelect id="f-tag" label="Tag" value={filters.tag} onChange={(v) => setFilter('tag', v)}
          options={[...new Set([...(filters.tag ? [filters.tag] : []), ...allTags])].map((t) => [t, t])} all="All tags" />
        <FilterSelect id="f-seen" label="Seen" value={filters.seen_within} onChange={(v) => setFilter('seen_within', v)}
          options={[['1h', 'Seen in 1 h'], ['24h', 'Seen in 24 h'], ['7d', 'Seen in 7 days'], ['30d', 'Seen in 30 days']]} all="Any time" />
        {active && (
          <Button small variant="ghost" icon={X} onClick={() => setParams({}, { replace: true })}>
            Clear filters
          </Button>
        )}
        <span className="min-w-0 flex-1" />
        <span className="text-[0.8125rem] whitespace-nowrap text-muted-foreground tabular-nums" aria-live="polite">
          {q.data && `${list.length} ${list.length === 1 ? 'install' : 'installs'}${q.hasNextPage ? ' loaded' : ''}`}
        </span>
      </div>

      {publisher && selected.size > 0 && (
        <div
          className="sticky top-16 z-10 flex flex-wrap items-center gap-2 rounded-xl border border-primary/30 bg-bg-accent px-4 py-2.5 shadow-card"
          role="toolbar"
          aria-label="Bulk actions"
        >
          <strong className="min-w-0 flex-1 font-semibold text-primary tabular-nums">{selected.size} selected</strong>
          <Button small icon={ArrowRightLeft} onClick={() => setBulk('channel')}>
            Move to channel…
          </Button>
          <Button small icon={Pin} onClick={() => setBulk('pin')}>
            Pin to version…
          </Button>
          <Button small icon={Undo2} onClick={() => setBulk('clear')}>
            Clear override
          </Button>
          <Button small icon={Tag} onClick={() => setBulk('tag')}>
            Tag…
          </Button>
          <Button small variant="ghost" onClick={() => setSelected(new Set())}>
            Deselect
          </Button>
        </div>
      )}

      <Panel flush label="Installs">
        {q.isPending ? (
          <LoadingRows cols={6} rows={6} />
        ) : q.error ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} />
        ) : list.length === 0 ? (
          active ? (
            <EmptyState icon={Search} dashed={false} title="No matching installs">
              Try different filters.
            </EmptyState>
          ) : (
            <EmptyState icon={MonitorSmartphone} dashed={false} title="No installs yet">
              An install appears here the first time it asks for <code className="font-mono">/v1/{product}/installs/&lt;id&gt;/manifest.json</code>.
            </EmptyState>
          )
        ) : (
          <DataTable
            caption="Installs"
            head={
              <>
                {publisher && (
                  <Th className="w-11 pe-0">
                    <Checkbox
                      aria-label="Select all"
                      checked={allSelected ? true : selected.size > 0 ? 'indeterminate' : false}
                      onCheckedChange={() => setSelected(allSelected ? new Set() : new Set(list.map((i) => i.install_id)))}
                      className="bg-input-background"
                    />
                  </Th>
                )}
                <Th>Install</Th>
                <Th>Platform</Th>
                <Th>Channel</Th>
                <Th>Version</Th>
                <Th>Last seen</Th>
                <Th>Last result</Th>
                <Th>Tags</Th>
              </>
            }
          >
            {list.map((i) => {
              const href = `${base}/installs/${encodeURIComponent(i.install_id)}`
              const sel = selected.has(i.install_id)
              return (
                <Row key={i.install_id} selected={sel} className="cursor-pointer" onClick={() => nav(href)} data-testid="install-row">
                  {publisher && (
                    <Td className="w-11 pe-0 max-md:justify-start" onClick={(e) => e.stopPropagation()}>
                      <Checkbox
                        aria-label={`Select ${i.name || i.install_id}`}
                        checked={sel}
                        onCheckedChange={() => toggle(i.install_id)}
                        className="bg-input-background"
                      />
                    </Td>
                  )}
                  <Td className="max-md:flex-col max-md:items-start max-md:gap-0">
                    <Link className="font-semibold" to={href} onClick={(e) => e.stopPropagation()}>
                      {i.name || <span className="font-mono">{i.install_id}</span>}
                    </Link>
                    {i.name && <div className="font-mono text-xs text-muted-foreground">{i.install_id}</div>}
                  </Td>
                  <Td label="Platform">
                    <Mono className="text-muted-foreground">{i.platform ?? '—'}</Mono>
                  </Td>
                  <Td label="Channel">
                    <ChannelCell i={i} />
                  </Td>
                  <Td label="Version">
                    <span className="inline-flex flex-wrap items-center gap-1.5">
                      <Mono>{i.version ?? '—'}</Mono>
                      {updatePending(i) && (
                        <Badge tone="warning" title={`Should run ${i.effective_version}`}>
                          update pending
                        </Badge>
                      )}
                    </span>
                  </Td>
                  <Td label="Last seen" className="text-muted-foreground" title={dateTime(i.last_seen)}>
                    {relative(i.last_seen)}
                  </Td>
                  <Td label="Last result">
                    <ResultBadge result={i.last_result} />
                  </Td>
                  <Td label="Tags">
                    {i.tags.length ? (
                      <span className="inline-flex flex-wrap gap-1">
                        {i.tags.map((t) => (
                          <Badge tone="neutral" key={t}>
                            {t}
                          </Badge>
                        ))}
                      </span>
                    ) : (
                      <Muted>—</Muted>
                    )}
                  </Td>
                </Row>
              )
            })}
          </DataTable>
        )}
        {q.hasNextPage && (
          <div className="flex justify-center border-t border-border-subtle p-3">
            <Button small onClick={() => void q.fetchNextPage()} busy={q.isFetchingNextPage}>
              Load more
            </Button>
          </div>
        )}
      </Panel>

      {bulk && (
        <BulkDialog
          product={product}
          ids={[...selected]}
          action={bulk}
          channels={(channels.data ?? []).map((c) => c.slug)}
          tags={allTags}
          onClose={() => setBulk(null)}
          onDone={() => {
            setBulk(null)
            setSelected(new Set())
          }}
        />
      )}
    </>
  )
}

function FilterSelect({
  id,
  label,
  value,
  onChange,
  options,
  all,
}: {
  id: string
  label: string
  value?: string
  onChange: (v: string) => void
  options: [string, string][]
  all: string
}) {
  return (
    <>
      <label className="sr-only" htmlFor={id}>
        {label}
      </label>
      <NativeSelect id={id} className={controlClass} value={value ?? ''} onChange={(e) => onChange(e.target.value)}>
        <NativeSelectOption value="">{all}</NativeSelectOption>
        {options.map(([v, l]) => (
          <NativeSelectOption key={v} value={v}>
            {l}
          </NativeSelectOption>
        ))}
      </NativeSelect>
    </>
  )
}

function BulkDialog({
  product,
  ids,
  action,
  channels,
  tags,
  onClose,
  onDone,
}: {
  product: string
  ids: string[]
  action: 'channel' | 'pin' | 'clear' | 'tag'
  channels: string[]
  tags: string[]
  onClose: () => void
  onDone: () => void
}) {
  const invalidate = useInvalidateProduct()
  const toast = useToast()
  const releases = useReleases(product, 'published')
  const published = (releases.data?.pages.flatMap((p) => p.items) ?? []).filter((r) => r.state === 'published')
  const [channel, setChannel] = useState(channels[0] ?? '')
  const [version, setVersion] = useState('')
  const [addTags, setAddTags] = useState('')
  const [removeTags, setRemoveTags] = useState<string[]>([])
  const n = ids.length
  const noun = n === 1 ? 'install' : `${n} installs`

  const set: BulkSet =
    action === 'channel'
      ? { assigned_channel: channel }
      : action === 'pin'
        ? { pinned_version: version }
        : action === 'clear'
          ? { assigned_channel: null, pinned_version: null }
          : {
              add_tags: addTags.split(/[\s,]+/).map((t) => t.trim()).filter(Boolean),
              remove_tags: removeTags,
            }
  const valid =
    action === 'channel' ? !!channel : action === 'pin' ? !!version : action === 'clear' ? true : !!(set.add_tags?.length || set.remove_tags?.length)

  const m = useMutation({
    mutationFn: () => api.bulkInstalls(product, ids, set),
    onSuccess: (res) => {
      void invalidate(product)
      // The server answers {updated: n}; ids it doesn't know are skipped.
      const updated = typeof (res as { updated?: unknown } | null)?.updated === 'number' ? (res as { updated: number }).updated : n
      toast(updated === 1 ? 'Updated 1 install.' : `Updated ${updated} installs.`)
      onDone()
    },
  })

  const title =
    action === 'channel' ? `Move ${noun} to a channel` : action === 'pin' ? `Pin ${noun} to a version` : action === 'clear' ? `Clear the override on ${noun}?` : `Tag ${noun}`

  return (
    <Dialog
      title={title}
      description={
        action === 'channel'
          ? 'An assignment overrides the channel the install asks for. The client is told which channel is in force.'
          : action === 'pin'
            ? 'A pin holds installs at one release, even an older one, until it is cleared.'
            : action === 'clear'
              ? 'Removes the channel assignment and the pin. They go back to the channel they ask for.'
              : 'Add or remove tags.'
      }
      onClose={onClose}
      busy={m.isPending}
      footer={
        <>
          <Button onClick={onClose} disabled={m.isPending}>
            Cancel
          </Button>
          <Button variant="primary" onClick={() => m.mutate()} disabled={!valid} busy={m.isPending}>
            {action === 'clear' ? 'Clear override' : 'Apply'}
          </Button>
        </>
      }
    >
      {action === 'channel' && (
        <Field label="Channel" htmlFor="b-channel">
          <NativeSelect id="b-channel" className={controlClass} value={channel} onChange={(e) => setChannel(e.target.value)}>
            {channels.map((c) => (
              <NativeSelectOption key={c} value={c}>
                {c}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
      )}
      {action === 'pin' && (
        <Field label="Version" htmlFor="b-version" hint="Installs on a newer version will be offered this one as an intentional downgrade.">
          <NativeSelect id="b-version" className={controlClass} value={version} onChange={(e) => setVersion(e.target.value)}>
            <NativeSelectOption value="">{releases.isPending ? 'Loading…' : 'Choose a release'}</NativeSelectOption>
            {published.map((r) => (
              <NativeSelectOption key={r.version} value={r.version}>
                {r.version}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
      )}
      {action === 'tag' && (
        <>
          <Field label="Add tags" htmlFor="b-add" hint="Separate tags with commas or spaces.">
            <Input id="b-add" className={controlClass} placeholder="lab, early-access" value={addTags} onChange={(e) => setAddTags(e.target.value)} />
          </Field>
          {tags.length > 0 && (
            <fieldset className="m-0 flex flex-col gap-2 border-0 p-0">
              <legend className="mb-1.5 p-0 text-sm font-semibold">Remove tags</legend>
              <div className="flex flex-wrap gap-x-5 gap-y-2">
                {tags.map((t) => (
                  <span key={t} className="flex items-center gap-2">
                    <Checkbox
                      id={`rm-${t}`}
                      checked={removeTags.includes(t)}
                      onCheckedChange={(v) => setRemoveTags((x) => (v === true ? [...x, t] : x.filter((y) => y !== t)))}
                      className="bg-input-background"
                    />
                    <label htmlFor={`rm-${t}`} className="cursor-pointer">
                      {t}
                    </label>
                  </span>
                ))}
              </div>
            </fieldset>
          )}
        </>
      )}
      {action === 'clear' && <Hint>Nothing else changes: tags stay, and the installs keep the version they run until their next check.</Hint>}
      <ErrorAlert error={m.error} />
    </Dialog>
  )
}
