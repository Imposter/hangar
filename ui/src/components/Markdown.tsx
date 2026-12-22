// SPDX-License-Identifier: MIT
//
// Release notes are Markdown, rendered sanitised: react-markdown builds React elements
// (never innerHTML), `skipHtml` drops raw HTML, and its default urlTransform removes
// javascript: and other unsafe URLs. GitHub-flavoured tables, task lists and autolinks
// come from remark-gfm.
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { cn } from '@/lib/cn'

export function Markdown({ source, empty, className }: { source: string; empty?: string; className?: string }) {
  if (!source.trim()) return <p className="m-0 text-muted-foreground">{empty ?? 'No release notes.'}</p>
  return (
    <div className={cn('hg-prose', className)}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        skipHtml
        components={{
          a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noopener noreferrer nofollow" />,
          img: ({ node: _node, alt }) => <span className="text-muted-foreground">[image: {alt || 'untitled'}]</span>,
        }}
      >
        {source}
      </ReactMarkdown>
    </div>
  )
}
