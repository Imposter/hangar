// SPDX-License-Identifier: MIT
import { Navigate, useSearchParams } from 'react-router-dom'
import { LogIn } from 'lucide-react'
import { ApiError } from '../api/client'
import { useMeQuery } from '../auth/session'
import { useInfo } from '../api/queries'
import { ErrorAlert } from '../components/States'
import { AuthCard } from '../components/AuthCard'
import { buttonClass, Loading, Notice } from '../components/kit'
import { safeReturnTo } from '../lib/returnTo'
import { cn } from '@/lib/cn'

/** The provider's display name from a 401 body, as a fallback to GET /api/v1/info. */
function providerName(err: unknown): string | null {
  if (!(err instanceof ApiError) || typeof err.body !== 'object' || err.body === null) return null
  const b = err.body as Record<string, unknown>
  const v = b.provider_name ?? b.provider
  return typeof v === 'string' && v ? v : null
}

export function SignIn() {
  const [params] = useSearchParams()
  const returnTo = safeReturnTo(params.get('return_to'))
  const q = useMeQuery()
  const info = useInfo()
  const failed = params.get('error')

  if (q.data) return <Navigate to={returnTo} replace />

  const notSignedIn = q.error instanceof ApiError && q.error.status === 401
  const provider = info.data?.provider_name ?? providerName(q.error)
  const href = `/auth/login?return_to=${encodeURIComponent(returnTo)}`
  const big = 'h-11 w-full text-[0.9375rem]'

  return (
    <AuthCard title="Sign in to Hangar" description="Publish releases and manage what your installs get.">
      {failed && (
        <Notice tone="danger" role="alert">
          <p className="m-0">Sign-in didn’t complete. Try again, or ask your administrator to check your access.</p>
        </Notice>
      )}
      {q.isPending ? (
        <div className="flex justify-center">
          <Loading label="Checking your session…" />
        </div>
      ) : notSignedIn || !q.error ? (
        <a className={cn(buttonClass('primary'), big)} href={href}>
          <LogIn aria-hidden="true" />
          {provider ? `Sign in with ${provider}` : 'Sign in with single sign-on'}
        </a>
      ) : (
        <>
          <ErrorAlert error={q.error} />
          <a className={cn(buttonClass('secondary'), big)} href={href}>
            Try signing in again
          </a>
        </>
      )}
      <p className="m-0 text-center text-[0.8125rem] text-muted-foreground">
        You’ll be redirected to your organization’s identity provider.
      </p>
    </AuthCard>
  )
}
