// SPDX-License-Identifier: MIT
//
// The signed-in user, from GET /api/v1/me (§5). 401 means "not signed in": the app sends
// the user to the sign-in page, which links to /auth/login?return_to=... .
import { useQuery } from '@tanstack/react-query'
import { createContext, useContext, type ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { api, ApiError, setCsrfToken } from '../api/client'
import type { Me } from '../api/types'
import { ErrorState } from '../components/States'
import { AuthCard } from '../components/AuthCard'
import { Loading } from '../components/kit'

const MeContext = createContext<Me | null>(null)

export const meQueryKey = ['me'] as const

export function useMeQuery() {
  return useQuery({
    queryKey: meQueryKey,
    queryFn: async () => {
      const me = await api.me()
      setCsrfToken(me.csrf_token)
      return me
    },
    retry: (count, e) => !(e instanceof ApiError && (e.status === 401 || e.status === 403)) && count < 2,
    staleTime: 5 * 60_000,
  })
}

/** Renders children only for a signed-in user; otherwise redirects to /sign-in. */
export function RequireAuth({ children }: { children: ReactNode }) {
  const q = useMeQuery()
  const loc = useLocation()
  if (q.isPending) {
    return (
      <div className="flex min-h-svh items-center justify-center bg-background">
        <Loading />
      </div>
    )
  }
  if (q.error instanceof ApiError && q.error.status === 401) {
    const back = loc.pathname + loc.search
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(back)}`} replace />
  }
  if (q.error) {
    return (
      <AuthCard>
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      </AuthCard>
    )
  }
  return <MeContext.Provider value={q.data}>{children}</MeContext.Provider>
}

export function useMe(): Me {
  const me = useContext(MeContext)
  if (!me) throw new Error('useMe outside RequireAuth')
  return me
}
