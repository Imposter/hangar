// SPDX-License-Identifier: MIT
//
// Release notes are Markdown, rendered sanitised: react-markdown builds React elements
// (never innerHTML), `skipHtml` drops raw HTML, and its default urlTransform removes
// javascript: and other unsafe URLs. GitHub-flavoured tables, task lists and autolinks
// come from remark-gfm.
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

export function Markdown({ source, empty }: { source: string; empty?: string }) {
  if (!source.trim()) return <p className="muted">{empty ?? 'No release notes.'}</p>
  return (
    <div className="md">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        skipHtml
        components={{
          a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noopener noreferrer nofollow" />,
          img: ({ node: _node, alt }) => <span className="muted">[image: {alt || 'untitled'}]</span>,
        }}
      >
        {source}
      </ReactMarkdown>
    </div>
  )
}
