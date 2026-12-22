// SPDX-License-Identifier: MIT
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useState } from 'react'
import { createBrowserRouter, createMemoryRouter, RouterProvider, type RouteObject } from 'react-router-dom'
import { ApiError } from './api/client'
import { RequireAuth } from './auth/session'
import { Layout } from './components/Layout'
import { ToastProvider } from './components/Toasts'
import { Audit } from './pages/Audit'
import { InstallPage } from './pages/InstallPage'
import { Installs } from './pages/Installs'
import { NotFound } from './pages/NotFound'
import { ProductPage } from './pages/Product'
import { Products } from './pages/Products'
import { EditRelease, NewRelease } from './pages/ReleaseEditor'
import { ReleasePage } from './pages/ReleasePage'
import { Settings } from './pages/Settings'
import { SignIn } from './pages/SignIn'

export const routes: RouteObject[] = [
  { path: '/sign-in', element: <SignIn /> },
  {
    element: (
      <RequireAuth>
        <Layout />
      </RequireAuth>
    ),
    children: [
      { index: true, element: <Products /> },
      { path: 'p/:product', element: <ProductPage /> },
      { path: 'p/:product/installs', element: <Installs /> },
      { path: 'p/:product/installs/:id', element: <InstallPage /> },
      { path: 'p/:product/releases/new', element: <NewRelease /> },
      { path: 'p/:product/releases/:version', element: <ReleasePage /> },
      { path: 'p/:product/releases/:version/edit', element: <EditRelease /> },
      { path: 'admin/audit', element: <Audit /> },
      { path: 'admin/settings', element: <Settings /> },
      { path: '*', element: <NotFound /> },
    ],
  },
]

export function makeQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 15_000,
        refetchOnWindowFocus: true,
        retry: (count, e) => !(e instanceof ApiError && e.status >= 400 && e.status < 500) && count < 2,
      },
    },
  })
}

export function App({ initialPath, client }: { initialPath?: string; client?: QueryClient }) {
  const [qc] = useState(() => client ?? makeQueryClient())
  const [router] = useState(() =>
    initialPath ? createMemoryRouter(routes, { initialEntries: [initialPath] }) : createBrowserRouter(routes),
  )
  return (
    <QueryClientProvider client={qc}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>
  )
}
