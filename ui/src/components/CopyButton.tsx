// SPDX-License-Identifier: MIT
import { useEffect, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { IconButton } from './kit'

export function CopyButton({ value, label = 'Copy' }: { value: string; label?: string }) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const t = setTimeout(() => setCopied(false), 1500)
    return () => clearTimeout(t)
  }, [copied])
  return (
    <IconButton
      small
      icon={copied ? Check : Copy}
      label={copied ? 'Copied' : label}
      className={copied ? 'text-success-foreground hover:text-success-foreground' : undefined}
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
    />
  )
}
