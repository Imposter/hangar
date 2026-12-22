// SPDX-License-Identifier: MIT
import { Navigate, useSearchParams } from 'react-router-dom'
import { ApiError } from '../api/client'
import { useMeQuery } from '../auth/session'
import { useInfo } from '../api/queries'
import { ErrorAlert, Spinner } from '../components/States'
import { safeReturnTo } from '../lib/returnTo'
import logo from '../assets/hangar.svg'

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

  return (
    <main className="signin">
      <div className="signin-card">
        <img src={logo} alt="" width={56} height={56} />
        <div>
          <h1>Sign in to Hangar</h1>
          <p className="sub">Publish and manage releases.</p>
        </div>
        {failed && (
          <div className="alert alert-error" role="alert" style={{ textAlign: 'left' }}>
            <p>Sign-in didn’t complete. Try again, or ask your administrator to check your access.</p>
          </div>
        )}
        {q.isPending ? (
          <div className="row" style={{ justifyContent: 'center' }}>
            <Spinner label="Checking your session…" />
          </div>
        ) : notSignedIn || !q.error ? (
          <a className="btn btn-primary btn-lg btn-block" href={href}>
            {provider ? `Sign in with ${provider}` : 'Sign in with single sign-on'}
          </a>
        ) : (
          <>
            <div style={{ textAlign: 'left' }}>
              <ErrorAlert error={q.error} />
            </div>
            <a className="btn btn-block" href={href}>
              Try signing in again
            </a>
          </>
        )}
        <p className="signin-foot">You’ll be redirected to your organization’s identity provider.</p>
      </div>
    </main>
  )
}
