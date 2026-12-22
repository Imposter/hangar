// SPDX-License-Identifier: MIT
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from './client'
import type { InstallFilters, ReleaseState } from './types'

export const keys = {
  products: ['products'] as const,
  channels: (p: string) => ['channels', p] as const,
  releases: (p: string, state = '') => ['releases', p, state] as const,
  release: (p: string, v: string) => ['release', p, v] as const,
  history: (p: string, c: string) => ['history', p, c] as const,
  audit: ['audit'] as const,
  platforms: (p: string) => ['platforms', p] as const,
  installs: (p: string, f: InstallFilters = {}) => ['installs', p, f] as const,
  install: (p: string, id: string) => ['install', p, id] as const,
}

export const usePlatforms = (product: string) =>
  useQuery({ queryKey: keys.platforms(product), queryFn: () => api.platforms(product) })

export const useInstalls = (product: string, f: InstallFilters) =>
  useInfiniteQuery({
    queryKey: keys.installs(product, f),
    queryFn: ({ pageParam }) => api.installs(product, { ...f, limit: 100, cursor: pageParam }),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.next_cursor ?? null,
  })

export const useInstall = (product: string, id: string) =>
  useQuery({ queryKey: keys.install(product, id), queryFn: () => api.install(product, id) })

export const useProducts = () => useQuery({ queryKey: keys.products, queryFn: api.products })

export const useProduct = (slug: string) =>
  useQuery({ queryKey: [...keys.products, slug] as const, queryFn: () => api.product(slug) })

export const useInfo = () => useQuery({ queryKey: ['info'], queryFn: api.info, staleTime: Infinity, retry: false })

export const useChannels = (product: string) =>
  useQuery({ queryKey: keys.channels(product), queryFn: () => api.channels(product) })

export const useReleases = (product: string, state: ReleaseState | '' = '') =>
  useInfiniteQuery({
    queryKey: keys.releases(product, state),
    queryFn: ({ pageParam }) => api.releases(product, { state, limit: 50, cursor: pageParam }),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.next_cursor ?? null,
  })

export const useRelease = (product: string, version: string) =>
  useQuery({ queryKey: keys.release(product, version), queryFn: () => api.release(product, version) })

export const useAudit = () =>
  useInfiniteQuery({
    queryKey: keys.audit,
    queryFn: ({ pageParam }) => api.audit({ limit: 100, cursor: pageParam }),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.next_cursor ?? null,
  })

/** Invalidate everything that depends on a product's releases and channels. */
export function useInvalidateProduct() {
  const qc = useQueryClient()
  return (product: string) =>
    Promise.all([
      qc.invalidateQueries({ queryKey: ['channels', product] }),
      qc.invalidateQueries({ queryKey: ['releases', product] }),
      qc.invalidateQueries({ queryKey: ['release', product] }),
      qc.invalidateQueries({ queryKey: ['history', product] }),
      qc.invalidateQueries({ queryKey: keys.products }),
      qc.invalidateQueries({ queryKey: keys.audit }),
      qc.invalidateQueries({ queryKey: ['installs', product] }),
      qc.invalidateQueries({ queryKey: ['install', product] }),
      qc.invalidateQueries({ queryKey: ['platforms', product] }),
    ])
}

export function useSetChannelRelease(product: string) {
  const invalidate = useInvalidateProduct()
  return useMutation({
    mutationFn: (v: { channel: string; version: string; allowDowngrade: boolean; rollout?: number }) =>
      api.setChannelRelease(product, v.channel, v.version, v.allowDowngrade, v.rollout),
    onSuccess: () => invalidate(product),
  })
}
