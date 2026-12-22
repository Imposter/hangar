// SPDX-License-Identifier: MIT
import { useState } from 'react'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/cn'
import { Hint, controlClass } from './kit'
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
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <label htmlFor={id} className="text-sm font-semibold">
          Release notes
        </label>
        <Tabs value={view} onValueChange={(v) => setView(v as View)}>
          <TabsList aria-label="Notes view" className="h-8">
            {tabs.map(([v, l]) => (
              <TabsTrigger key={v} value={v} className="px-2.5 text-[0.8125rem]">
                {l}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>
      <div className={cn('grid gap-3', view === 'split' && 'md:grid-cols-2')}>
        <Textarea
          id={id}
          className={cn(controlClass, 'min-h-64 font-mono text-[0.8125rem] leading-relaxed', view === 'preview' && 'hidden')}
          value={value}
          readOnly={readOnly}
          onChange={(e) => onChange(e.target.value)}
          placeholder={'## What’s new\n\n- Faster start-up\n- Fixed a crash when the network drops'}
          spellCheck
        />
        <div
          className={cn('min-h-64 overflow-auto rounded-md border border-dashed bg-surface-sunken px-4 py-3', view === 'write' && 'hidden')}
          aria-label="Preview"
          data-testid="notes-preview"
        >
          <Markdown source={value} empty="Nothing to preview yet." />
        </div>
      </div>
      <Hint>Markdown. Raw HTML is not rendered. Clients get the text and a short plain summary.</Hint>
    </div>
  )
}
