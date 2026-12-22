// SPDX-License-Identifier: MIT
import type { ReleaseState } from '../api/types'

const tone: Record<ReleaseState, string> = {
  draft: 'badge-warning',
  published: 'badge-success',
  yanked: 'badge-danger',
}
const label: Record<ReleaseState, string> = { draft: 'Draft', published: 'Published', yanked: 'Yanked' }

export function StateBadge({ state }: { state: ReleaseState }) {
  return <span className={`badge ${tone[state]}`}>{label[state]}</span>
}

export function ChannelChips({ channels }: { channels: string[] }) {
  if (!channels.length) return <span className="muted">—</span>
  return (
    <span className="chips">
      {channels.map((c) => (
        <span key={c} className="badge badge-primary">
          {c}
        </span>
      ))}
    </span>
  )
}
