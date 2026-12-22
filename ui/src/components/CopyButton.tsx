// SPDX-License-Identifier: MIT
import { useEffect, useState } from 'react'
import { IconCheck, IconCopy } from './Icons'

export function CopyButton({ value, label = 'Copy' }: { value: string; label?: string }) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const t = setTimeout(() => setCopied(false), 1500)
    return () => clearTimeout(t)
  }, [copied])
  return (
    <button
      type="button"
      className="btn btn-ghost btn-sm"
      aria-label={copied ? 'Copied' : label}
      title={copied ? 'Copied' : label}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(value)
          setCopied(true)
        } catch {
          // Clipboard blocked (insecure origin or permissions): select-and-copy fallback.
          const ta = document.createElement('textarea')
          ta.value = value
          document.body.appendChild(ta)
          ta.select()
          try {
            document.execCommand('copy')
            setCopied(true)
          } finally {
            ta.remove()
          }
        }
      }}
    >
      {copied ? <IconCheck /> : <IconCopy />}
    </button>
  )
}
