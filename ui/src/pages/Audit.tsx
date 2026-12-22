// SPDX-License-Identifier: MIT
import { useMemo, useState } from 'react'
import { History, Lock, Search } from 'lucide-react'
import { useAudit } from '../api/queries'
import type { AuditEntry } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ErrorState, LoadingRows } from '../components/States'
import { DataTable, Row, Td, Th } from '../components/DataTable'
import { Badge, Button, EmptyState, Mono, Muted, PageHeader, Panel, controlClass } from '../components/kit'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { dateTime, relative } from '../lib/format'

export function AdminOnly() {
  return (
    <EmptyState icon={Lock} title="Administrators only">
      This page needs the admin role.
    </EmptyState>
  )
}

const json = (v: unknown) => (v === undefined || v === null ? '' : JSON.stringify(v, null, 2))

export function Audit() {
  const me = useMe()
  if (!can.admin(me)) return <AdminOnly />
  return <AuditInner />
}

function AuditInner() {
  const q = useAudit()
  const [text, setText] = useState('')
  const [action, setAction] = useState('')
  const all = useMemo(() => q.data?.pages.flatMap((p) => p.items) ?? [], [q.data])
  const actions = useMemo(() => [...new Set(all.map((e) => e.action))].sort(), [all])
  const needle = text.trim().toLowerCase()
  const rows = all.filter(
    (e) =>
      (!action || e.action === action) &&
      (!needle || `${e.actor.name} ${e.actor.sub} ${e.action} ${e.target}`.toLowerCase().includes(needle)),
  )

  return (
    <>
      <PageHeader title="Audit log" subtitle="Every change: who, what, when, and the state before and after." />
      <div className="flex flex-wrap items-center gap-2.5">
        <div className="relative flex-[1_0_100%] md:flex-[0_1_20rem]" role="search">
          <label className="sr-only" htmlFor="audit-q">
            Filter
          </label>
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input
            id="audit-q"
            className={`${controlClass} ps-9`}
            type="search"
            placeholder="Filter by person, action or target"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </div>
        <label className="sr-only" htmlFor="audit-action">
          Action
        </label>
        <NativeSelect id="audit-action" className={controlClass} value={action} onChange={(e) => setAction(e.target.value)}>
          <NativeSelectOption value="">All actions</NativeSelectOption>
          {actions.map((a) => (
            <NativeSelectOption key={a} value={a}>
              {a}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <span className="min-w-0 flex-1" />
        <span className="text-[0.8125rem] whitespace-nowrap text-muted-foreground tabular-nums" aria-live="polite">
          {q.data && `${rows.length} ${rows.length === 1 ? 'entry' : 'entries'}${q.hasNextPage ? ' loaded so far' : ''}`}
        </span>
      </div>
      <Panel flush label="Audit entries">
        {q.isPending ? (
          <LoadingRows cols={4} rows={6} />
        ) : q.error ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} />
        ) : rows.length === 0 ? (
          <EmptyState icon={History} dashed={false} title={all.length ? 'No matching entries' : 'Nothing has happened yet'}>
            {all.length ? 'Try a different filter.' : 'Changes to products, releases and channels show up here.'}
          </EmptyState>
        ) : (
          <DataTable
            caption="Audit log"
            head={
              <>
                <Th>When</Th>
                <Th>Who</Th>
                <Th>Action</Th>
                <Th>Target</Th>
                <Th>Change</Th>
              </>
            }
          >
            {rows.map((e, i) => (
              <AuditRow key={e.id || i} e={e} />
            ))}
          </DataTable>
        )}
        {q.hasNextPage && (
          <div className="flex justify-center border-t border-border-subtle p-3">
            <Button small onClick={() => void q.fetchNextPage()} busy={q.isFetchingNextPage}>
              Load older entries
            </Button>
          </div>
        )}
      </Panel>
    </>
  )
}

function AuditRow({ e }: { e: AuditEntry }) {
  const before = json(e.before)
  const after = json(e.after)
  return (
    <Row>
      <Td label="When" title={dateTime(e.at)} className="text-muted-foreground">
        {relative(e.at)}
      </Td>
      <Td label="Who" className="font-medium text-foreground">
        <span title={e.actor.sub}>{e.actor.name || e.actor.sub}</span>
      </Td>
      <Td label="Action">
        <Badge tone="neutral" mono>
          {e.action}
        </Badge>
      </Td>
      <Td label="Target" wrap>
        <Mono className="break-all">{e.target}</Mono>
      </Td>
      <Td label="Change" wrap className="align-top">
        {before || after ? (
          <details className="group max-w-[28rem] text-start">
            <summary className="cursor-pointer list-none text-[0.8125rem] font-medium text-primary marker:hidden">
              <span className="group-open:hidden">Show details</span>
              <span className="hidden group-open:inline">Hide details</span>
            </summary>
            <div className="mt-2 flex flex-col gap-2">
              {before && (
                <div>
                  <div className="mb-1 text-xs text-muted-foreground">Before</div>
                  <pre className="m-0 max-h-60 overflow-auto rounded-lg border bg-surface-sunken p-2.5 font-mono text-xs">{before}</pre>
                </div>
              )}
              {after && (
                <div>
                  <div className="mb-1 text-xs text-muted-foreground">After</div>
                  <pre className="m-0 max-h-60 overflow-auto rounded-lg border bg-surface-sunken p-2.5 font-mono text-xs">{after}</pre>
                </div>
              )}
            </div>
          </details>
        ) : (
          <Muted>—</Muted>
        )}
      </Td>
    </Row>
  )
}
