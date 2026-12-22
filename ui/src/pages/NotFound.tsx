// SPDX-License-Identifier: MIT
import { Link } from 'react-router-dom'
import { Empty } from '../components/States'
import { IconSearch } from '../components/Icons'

export function NotFound() {
  return (
    <div className="panel">
      <Empty icon={<IconSearch />} title="Page not found" actions={<Link className="btn" to="/">Back to products</Link>}>
        There’s nothing at this address.
      </Empty>
    </div>
  )
}
