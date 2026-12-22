// SPDX-License-Identifier: MIT
import type { ReleaseState } from '../api/types'
import { Badge, Muted, type Tone } from './kit'

const tone: Record<ReleaseState, Tone> = { draft: 'warning', published: 'success', yanked: 'danger' }
const label: Record<ReleaseState, string> = { draft: 'Draft', published: 'Published', yanked: 'Yanked' }

export function StateBadge({ state }: { state: ReleaseState }) {
  return <Badge tone={tone[state]}>{label[state]}</Badge>
}

export function ChannelChips({ channels }: { channels: string[] }) {
  if (!channels.length) return <Muted>—</Muted>
  return (
    <span className="flex flex-wrap items-center gap-1">
      {channels.map((c) => (
        <Badge key={c} tone="primary">
          {c}
        </Badge>
      ))}
    </span>
  )
}
