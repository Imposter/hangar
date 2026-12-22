// SPDX-License-Identifier: MIT
//
// §13.6 Installs page: every running copy of the product that identifies itself, with its
// effective channel and release (§13.2, computed by the server), filters, and bulk
// actions for publishers.
import { useMutation } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api } from '../api/client'
import { useChannels, useInstalls, useInvalidateProduct, usePlatforms, useReleases } from '../api/queries'
import type { BulkSet, Install, InstallFilters, InstallResult } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Dialog } from '../components/Dialog'
import { Empty, ErrorAlert, ErrorState, LoadingRows } from '../components/States'
import { IconBox } from '../components/Icons'
import { useToast } from '../components/Toasts'
import { dateTime, relative } from '../lib/format'
import { compare } from '../lib/semver'

const FILTER_KEYS = ['q', 'channel', 'version', 'platform', 'tag', 'seen_within'] as const

export function ResultBadge({ result }: { result: InstallResult }) {
  if (result === 'none') return <span className="muted">—</span>
  const tone = result === 'ok' ? 'badge-success' : result === 'failed' ? 'badge-danger' : 'badge-warning'
  const label = result === 'ok' ? 'OK' : result === 'failed' ? 'Failed' : 'Rolled back'
  return <span className={`badge ${tone}`}>{label}</span>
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
    <span className="chips">
      <span className="badge badge-primary">{i.effective_channel ?? '—'}</span>
      {i.assigned_channel && (
        <span className="badge badge-info" title={`Assigned by an admin; it asked for ${i.requested_channel ?? 'nothing'}`}>
          override
        </span>
      )}
      {i.pinned_version && (
        <span className={`badge ${i.pin_invalid ? 'badge-danger' : 'badge-warning'}`} title={i.pin_invalid ? 'The pinned release is not published or was yanked' : `Held at ${i.pinned_version}`}>
          {i.pin_invalid ? 'pin invalid' : `pinned ${i.pinned_version}`}
        </span>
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
      <div className="page-head">
        <div>
          <div className="crumbs">
            <Link to="/">Products</Link>
            <span>/</span>
            <Link to={base}>{product}</Link>
            <span>/</span>
          </div>
          <h1>Installs</h1>
          <p className="muted">Running copies that check for updates with an install ID.</p>
        </div>
      </div>

      <section className="panel">
        <div className="panel-head">
          <div className="toolbar grow" role="search">
            <label className="sr-only" htmlFor="f-q">
              Search
            </label>
            <input
              id="f-q"
              className="input"
              type="search"
              placeholder="Search name or ID"
              defaultValue={filters.q ?? ''}
              onChange={(e) => setFilter('q', e.target.value.trim())}
            />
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
              <button className="btn btn-ghost btn-sm" onClick={() => setParams({}, { replace: true })}>
                Clear filters
              </button>
            )}
          </div>
        </div>

        {q.isPending ? (
          <LoadingRows cols={6} rows={6} />
        ) : q.error ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} />
        ) : list.length === 0 ? (
          active ? (
            <Empty title="No matching installs">Try different filters.</Empty>
          ) : (
            <Empty icon={<IconBox />} title="No installs yet">
              An install appears here the first time it asks for{' '}
              <code>/v1/{product}/installs/&lt;id&gt;/manifest.json</code>.
            </Empty>
          )
        ) : (
          <div className="table-wrap">
            <table className="table stackable">
              <thead>
                <tr>
                  {publisher && (
                    <th className="check-cell">
                      <input
                        type="checkbox"
                        aria-label="Select all"
                        checked={allSelected}
                        onChange={() => setSelected(allSelected ? new Set() : new Set(list.map((i) => i.install_id)))}
                      />
                    </th>
                  )}
                  <th>Install</th>
                  <th>Platform</th>
                  <th>Channel</th>
                  <th>Version</th>
                  <th>Last seen</th>
                  <th>Last result</th>
                  <th>Tags</th>
                </tr>
              </thead>
              <tbody>
                {list.map((i) => {
                  const href = `${base}/installs/${encodeURIComponent(i.install_id)}`
                  return (
                    <tr key={i.install_id} className="clickable" onClick={() => nav(href)} data-testid="install-row">
                      {publisher && (
                        <td className="check-cell" data-label="Select" onClick={(e) => e.stopPropagation()}>
                          <input
                            type="checkbox"
                            aria-label={`Select ${i.name || i.install_id}`}
                            checked={selected.has(i.install_id)}
                            onChange={() => toggle(i.install_id)}
                          />
                        </td>
                      )}
                      <td className="primary-cell" data-label="Install">
                        <Link to={href} onClick={(e) => e.stopPropagation()}>
                          {i.name || <span className="mono">{i.install_id}</span>}
                        </Link>
                        {i.name && <div className="mono small muted">{i.install_id}</div>}
                      </td>
                      <td data-label="Platform" className="mono small">
                        {i.platform ?? '—'}
                      </td>
                      <td data-label="Channel">
                        <ChannelCell i={i} />
                      </td>
                      <td data-label="Version">
                        <span className="chips">
                          <code>{i.version ?? '—'}</code>
                          {updatePending(i) && (
                            <span className="badge badge-warning" title={`Should run ${i.effective_version}`}>
                              update pending
                            </span>
                          )}
                        </span>
                      </td>
                      <td data-label="Last seen" className="nowrap" title={dateTime(i.last_seen)}>
                        {relative(i.last_seen)}
                      </td>
                      <td data-label="Last result">
                        <ResultBadge result={i.last_result} />
                      </td>
                      <td data-label="Tags">
                        {i.tags.length ? (
                          <span className="chips">
                            {i.tags.map((t) => (
                              <span className="badge" key={t}>
                                {t}
                              </span>
                            ))}
                          </span>
                        ) : (
                          <span className="muted">—</span>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
        {q.hasNextPage && (
          <div className="panel-body" style={{ textAlign: 'center' }}>
            <button className="btn" onClick={() => void q.fetchNextPage()} disabled={q.isFetchingNextPage}>
              {q.isFetchingNextPage ? 'Loading…' : 'Load more'}
            </button>
          </div>
        )}
      </section>

      {publisher && selected.size > 0 && (
        <div className="bulkbar" role="toolbar" aria-label="Bulk actions">
          <strong className="grow">{selected.size} selected</strong>
          <button className="btn btn-sm" onClick={() => setBulk('channel')}>
            Move to channel…
          </button>
          <button className="btn btn-sm" onClick={() => setBulk('pin')}>
            Pin to version…
          </button>
          <button className="btn btn-sm" onClick={() => setBulk('clear')}>
            Clear override
          </button>
          <button className="btn btn-sm" onClick={() => setBulk('tag')}>
            Tag…
          </button>
          <button className="btn btn-sm" onClick={() => setSelected(new Set())}>
            Deselect
          </button>
        </div>
      )}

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
      <select id={id} className="select" value={value ?? ''} onChange={(e) => onChange(e.target.value)}>
        <option value="">{all}</option>
        {options.map(([v, l]) => (
          <option key={v} value={v}>
            {l}
          </option>
        ))}
      </select>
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
          <button className="btn" onClick={onClose} disabled={m.isPending}>
            Cancel
          </button>
          <button className="btn btn-primary" onClick={() => m.mutate()} disabled={!valid || m.isPending}>
            {m.isPending ? 'Saving…' : action === 'clear' ? 'Clear override' : 'Apply'}
          </button>
        </>
      }
    >
      {action === 'channel' && (
        <div className="field">
          <label htmlFor="b-channel">Channel</label>
          <select id="b-channel" className="select" value={channel} onChange={(e) => setChannel(e.target.value)}>
            {channels.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
        </div>
      )}
      {action === 'pin' && (
        <div className="field">
          <label htmlFor="b-version">Version</label>
          <select id="b-version" className="select" value={version} onChange={(e) => setVersion(e.target.value)}>
            <option value="">{releases.isPending ? 'Loading…' : 'Choose a release'}</option>
            {published.map((r) => (
              <option key={r.version} value={r.version}>
                {r.version}
              </option>
            ))}
          </select>
          <span className="hint">Installs on a newer version will be offered this one as an intentional downgrade.</span>
        </div>
      )}
      {action === 'tag' && (
        <>
          <div className="field">
            <label htmlFor="b-add">Add tags</label>
            <input id="b-add" className="input" placeholder="lab, early-access" value={addTags} onChange={(e) => setAddTags(e.target.value)} />
          </div>
          {tags.length > 0 && (
            <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
              <legend className="label">Remove tags</legend>
              <div className="row">
                {tags.map((t) => (
                  <label key={t} className="check">
                    <input
                      type="checkbox"
                      checked={removeTags.includes(t)}
                      onChange={(e) => setRemoveTags((x) => (e.target.checked ? [...x, t] : x.filter((y) => y !== t)))}
                    />
                    <span>{t}</span>
                  </label>
                ))}
              </div>
            </fieldset>
          )}
        </>
      )}
      <ErrorAlert error={m.error} />
    </Dialog>
  )
}
