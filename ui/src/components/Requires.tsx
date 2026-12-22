// SPDX-License-Identifier: MIT
//
// `requires` (§2): free string keys and values that Hangar stores, shows and returns but
// never interprets, e.g. {"hw": ">=B", "os": ">=14.0"}. Each client checks it itself.
import type { Requires } from '../api/types'
import { Plus, X } from 'lucide-react'
import { Input } from '@/components/ui/input'
import { Badge, Button, FieldError, Hint, IconButton, Muted, controlClass } from './kit'

export type Row = { key: string; value: string }

export const toRows = (r: Requires): Row[] => Object.entries(r).map(([key, value]) => ({ key, value }))

export function fromRows(rows: Row[]): Requires {
  const out: Requires = {}
  for (const r of rows) if (r.key.trim()) out[r.key.trim()] = r.value.trim()
  return out
}

export function rowsError(rows: Row[]): string | null {
  const keys = rows.map((r) => r.key.trim()).filter(Boolean)
  if (new Set(keys).size !== keys.length) return 'Each key can appear only once.'
  if (rows.some((r) => !r.key.trim() && r.value.trim())) return 'A value needs a key.'
  return null
}

export function RequiresEditor({ rows, onChange, readOnly }: { rows: Row[]; onChange: (r: Row[]) => void; readOnly?: boolean }) {
  const set = (i: number, patch: Partial<Row>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  const err = rowsError(rows)
  return (
    <fieldset className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
      <legend className="mb-1.5 p-0 text-sm font-semibold">Requires (optional)</legend>
      {rows.length === 0 && readOnly && <Muted>Nothing</Muted>}
      {rows.length > 0 && (
        <div className="flex flex-col gap-2">
          {rows.map((r, i) => (
            <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-center gap-2" key={i}>
              <Input
                className={`${controlClass} font-mono`}
                aria-label={`Requirement ${i + 1} key`}
                placeholder="key, e.g. os"
                value={r.key}
                readOnly={readOnly}
                onChange={(e) => set(i, { key: e.target.value })}
              />
              <Input
                className={`${controlClass} font-mono`}
                aria-label={`Requirement ${i + 1} value`}
                placeholder="value, e.g. >=14.0"
                value={r.value}
                readOnly={readOnly}
                onChange={(e) => set(i, { value: e.target.value })}
              />
              {!readOnly && (
                <IconButton icon={X} label={`Remove requirement ${r.key || i + 1}`} onClick={() => onChange(rows.filter((_, j) => j !== i))} />
              )}
            </div>
          ))}
        </div>
      )}
      {!readOnly && (
        <div>
          <Button small icon={Plus} onClick={() => onChange([...rows, { key: '', value: '' }])}>
            Add requirement
          </Button>
        </div>
      )}
      {err ? (
        <FieldError>{err}</FieldError>
      ) : (
        <Hint>
          Free keys and values that clients check themselves, like <code>os</code> → <code>&gt;=14.0</code>. Hangar stores and returns them but
          never interprets them.
        </Hint>
      )}
    </fieldset>
  )
}

export function RequiresView({ requires }: { requires: Requires }) {
  const entries = Object.entries(requires)
  if (!entries.length) return <Muted>Nothing</Muted>
  return (
    <span className="inline-flex flex-wrap gap-1">
      {entries.map(([k, v]) => (
        <Badge key={k} tone="neutral" mono title={`${k} ${v}`}>
          {k} {v}
        </Badge>
      ))}
    </span>
  )
}
