// SPDX-License-Identifier: MIT
import { useState } from 'react'
import { Markdown } from './Markdown'

type View = 'split' | 'write' | 'preview'

export function NotesEditor({
  value,
  onChange,
  id = 'notes',
  readOnly,
}: {
  value: string
  onChange: (v: string) => void
  id?: string
  readOnly?: boolean
}) {
  const narrow = typeof window !== 'undefined' && window.matchMedia?.('(max-width: 720px)').matches
  const [view, setView] = useState<View>(narrow ? 'write' : 'split')
  const tabs: [View, string][] = narrow
    ? [
        ['write', 'Write'],
        ['preview', 'Preview'],
      ]
    : [
        ['split', 'Split'],
        ['write', 'Write'],
        ['preview', 'Preview'],
      ]
  return (
    <div className="stack-sm">
      <div className="row" style={{ justifyContent: 'space-between' }}>
        <label htmlFor={id} className="label">
          Release notes
        </label>
        <div className="tabs" role="tablist" aria-label="Notes view">
          {tabs.map(([v, l]) => (
            <button key={v} type="button" role="tab" aria-selected={view === v} onClick={() => setView(v)}>
              {l}
            </button>
          ))}
        </div>
      </div>
      <div className="notes-editor" data-view={view}>
        <textarea
          id={id}
          className="textarea mono"
          value={value}
          readOnly={readOnly}
          onChange={(e) => onChange(e.target.value)}
          placeholder={'## What’s new\n\n- Faster start-up\n- Fixed a crash when the network drops'}
          spellCheck
        />
        <div className="preview" aria-label="Preview" data-testid="notes-preview">
          <Markdown source={value} empty="Nothing to preview yet." />
        </div>
      </div>
      <span className="hint">Markdown. Raw HTML is not rendered. Clients get the text and a short plain summary.</span>
    </div>
  )
}
