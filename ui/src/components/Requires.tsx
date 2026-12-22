// SPDX-License-Identifier: MIT
//
// `requires` (§2): free string keys and values that Hangar stores, shows and returns but
// never interprets, e.g. {"hw": ">=B", "os": ">=14.0"}. Each client checks it itself.
import type { Requires } from '../api/types'
import { IconPlus, IconX } from './Icons'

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
    <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
      <legend className="label" style={{ padding: 0, marginBottom: '0.35rem' }}>
        Requires (optional)
      </legend>
      {rows.length === 0 && readOnly && <span className="muted">Nothing</span>}
      <div className="stack-sm">
        {rows.map((r, i) => (
          <div className="kv-row" key={i}>
            <input
              className="input mono"
              aria-label={`Requirement ${i + 1} key`}
              placeholder="key, e.g. os"
              value={r.key}
              readOnly={readOnly}
              onChange={(e) => set(i, { key: e.target.value })}
            />
            <input
              className="input mono"
              aria-label={`Requirement ${i + 1} value`}
              placeholder="value, e.g. >=14.0"
              value={r.value}
              readOnly={readOnly}
              onChange={(e) => set(i, { value: e.target.value })}
            />
            {!readOnly && (
              <button
                type="button"
                className="btn btn-ghost btn-sm"
                aria-label={`Remove requirement ${r.key || i + 1}`}
                onClick={() => onChange(rows.filter((_, j) => j !== i))}
              >
                <IconX />
              </button>
            )}
          </div>
        ))}
      </div>
      {!readOnly && (
        <div>
          <button type="button" className="btn btn-sm" onClick={() => onChange([...rows, { key: '', value: '' }])}>
            <IconPlus /> Add requirement
          </button>
        </div>
      )}
      {err ? (
        <span className="field-error">{err}</span>
      ) : (
        <span className="hint">
          Free keys and values that clients check themselves, like <code>os</code> → <code>&gt;=14.0</code>. Hangar
          stores and returns them but never interprets them.
        </span>
      )}
    </fieldset>
  )
}

export function RequiresView({ requires }: { requires: Requires }) {
  const entries = Object.entries(requires)
  if (!entries.length) return <span className="muted">Nothing</span>
  return (
    <span className="chips">
      {entries.map(([k, v]) => (
        <code key={k} className="badge" title={`${k} ${v}`}>
          {k} {v}
        </code>
      ))}
    </span>
  )
}
