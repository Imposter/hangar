// SPDX-License-Identifier: MIT
import { SearchX } from 'lucide-react'
import { ButtonLink, EmptyState, PageHeader } from '../components/kit'

export function NotFound() {
  return (
    <>
      <PageHeader title="Page not found" />
      <EmptyState icon={SearchX} title="There’s nothing at this address" actions={<ButtonLink to="/">Back to products</ButtonLink>}>
        The link may be out of date, or the product may have been deleted.
      </EmptyState>
    </>
  )
}
