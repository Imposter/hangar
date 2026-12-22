// SPDX-License-Identifier: MIT
//
// Artifacts grouped by platform (§2): each platform has at most one installable file,
// the one clients on that platform are offered, plus any extra files kept for people.
import type { Artifact } from '../api/types'
import { artifactDownloadUrl } from '../api/client'
import { bytes } from '../lib/format'
import { CopyButton } from './CopyButton'
import { Download, File, Trash2 } from 'lucide-react'
import { buttonVariants } from '@/components/ui/button'
import { cn } from '@/lib/cn'
import { Badge, IconButton, Mono } from './kit'

export function groupByPlatform(artifacts: Artifact[]): [string, Artifact[]][] {
  const m = new Map<string, Artifact[]>()
  for (const a of artifacts) m.set(a.platform, [...(m.get(a.platform) ?? []), a])
  const order = (p: string) => (p === 'any' ? '' : p)
  return [...m.entries()]
    .sort(([a], [b]) => order(a).localeCompare(order(b)))
    .map(([p, xs]) => [p, xs.sort((x, y) => (x.role === y.role ? x.name.localeCompare(y.name) : x.role === 'installable' ? -1 : 1))])
}

export function ArtifactList({
  artifacts,
  published,
  onDelete,
  deleting,
}: {
  artifacts: Artifact[]
  /** Published: link the public client URL (§7.2). Otherwise the publisher-API download, if any. */
  published?: boolean
  onDelete?: (a: Artifact) => void
  deleting?: string | null
}) {
  return (
    <div aria-label="Artifacts" className="flex flex-col">
      {groupByPlatform(artifacts).map(([platform, list]) => (
        <section
          key={platform}
          aria-label={`Platform ${platform}`}
          data-testid={`platform-${platform}`}
          className="border-t border-border-subtle first:border-t-0"
        >
          <div className="flex items-center justify-between gap-2 bg-surface-sunken px-4 py-1.5 text-xs">
            <Mono className="font-semibold text-soft-foreground">{platform}</Mono>
            <span className="text-warning-foreground">
              {platform === 'any' || list.some((a) => a.role === 'installable') ? '' : 'no installable file'}
            </span>
          </div>
          <ul className="m-0 list-none p-0">
            {list.map((a) => {
              const publicHref = artifactDownloadUrl(a.sha256, a.name)
              const href = published ? publicHref : (a.download_url ?? null)
              return (
                <li key={a.name} className="flex flex-col gap-1 border-t border-border-subtle px-4 py-3 first:border-t-0">
                  <div className="flex flex-wrap items-center gap-2.5">
                    <File className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                    {href ? (
                      <a className="min-w-0 font-medium break-all" href={href} download>
                        {a.name}
                      </a>
                    ) : (
                      <span className="min-w-0 font-medium break-all">{a.name}</span>
                    )}
                    <Badge tone={a.role === 'installable' ? 'primary' : 'neutral'}>{a.role === 'installable' ? 'Installable' : 'Extra'}</Badge>
                    <span className="text-[0.8125rem] text-muted-foreground tabular-nums">{bytes(a.size)}</span>
                    <span className="flex-1" />
                    <span className="flex items-center gap-0.5">
                      {published && (
                        <CopyButton value={new URL(publicHref, window.location.origin).toString()} label={`Copy download URL of ${a.name}`} />
                      )}
                      {href && (
                        <a
                          className={cn(buttonVariants({ variant: 'ghost', size: 'icon-sm' }), 'text-muted-foreground hover:text-foreground')}
                          href={href}
                          download
                          aria-label={`Download ${a.name}`}
                          title="Download"
                        >
                          <Download aria-hidden="true" />
                        </a>
                      )}
                      {onDelete && (
                        <IconButton
                          small
                          icon={Trash2}
                          label={`Remove ${a.name}`}
                          className="hover:text-destructive"
                          onClick={() => onDelete(a)}
                          disabled={deleting === a.name}
                        />
                      )}
                    </span>
                  </div>
                  <div className="flex min-w-0 items-center gap-1 ps-6.5 font-mono text-xs text-muted-foreground">
                    <span className="min-w-0 truncate" title={a.sha256}>
                      sha256 {a.sha256}
                    </span>
                    <CopyButton value={a.sha256} label={`Copy SHA-256 of ${a.name}`} />
                  </div>
                </li>
              )
            })}
          </ul>
        </section>
      ))}
    </div>
  )
}
