// SPDX-License-Identifier: MIT
//
// Artifacts grouped by platform (§2): each platform has at most one installable file,
// the one clients on that platform are offered, plus any extra files kept for people.
import type { Artifact } from '../api/types'
import { artifactDownloadUrl } from '../api/client'
import { bytes } from '../lib/format'
import { CopyButton } from './CopyButton'
import { IconDownload, IconTrash } from './Icons'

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
    <div aria-label="Artifacts">
      {groupByPlatform(artifacts).map(([platform, list]) => (
        <section key={platform} aria-label={`Platform ${platform}`} data-testid={`platform-${platform}`}>
          <div className="group-head">
            <span className="mono">{platform}</span>
            <span>{platform === 'any' || list.some((a) => a.role === 'installable') ? '' : 'no installable file'}</span>
          </div>
          <ul className="artifacts">
            {list.map((a) => {
              const publicHref = artifactDownloadUrl(a.sha256, a.name)
              const href = published ? publicHref : (a.download_url ?? null)
              const downloadable = !!href
              return (
                <li key={a.name}>
                  <div className="artifact-line">
                    {href ? (
                      <a className="artifact-name" href={href} download>
                        {a.name}
                      </a>
                    ) : (
                      <span className="artifact-name">{a.name}</span>
                    )}
                    <span className={`badge ${a.role === 'installable' ? 'badge-primary' : ''}`}>
                      {a.role === 'installable' ? 'Installable' : 'Extra'}
                    </span>
                    <span className="muted small">{bytes(a.size)}</span>
                    <span className="grow" />
                    {published && (
                      <CopyButton
                        value={new URL(publicHref, window.location.origin).toString()}
                        label={`Copy download URL of ${a.name}`}
                      />
                    )}
                    {downloadable && href && (
                      <a className="btn btn-ghost btn-sm" href={href} download aria-label={`Download ${a.name}`} title="Download">
                        <IconDownload />
                      </a>
                    )}
                    {onDelete && (
                      <button
                        className="btn btn-ghost btn-sm"
                        onClick={() => onDelete(a)}
                        disabled={deleting === a.name}
                        aria-label={`Remove ${a.name}`}
                        title="Remove"
                      >
                        <IconTrash />
                      </button>
                    )}
                  </div>
                  <div className="sha">
                    <span>sha256 {a.sha256}</span>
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
