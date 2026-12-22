// SPDX-License-Identifier: MIT
//
// Artifact upload with progress. fetch() has no upload progress, so this uses
// XMLHttpRequest. The default is the raw-body `PUT .../artifacts/{name}` (the file is
// streamed by the browser, nothing is buffered in JS); `variant: 'form'` uses the
// `POST .../artifacts/{name}/form` multipart variant instead (§8).

import { artifactUploadPath, errorFrom, getCsrfToken, url, ApiError } from './client'
import * as N from './normalize'
import type { Artifact } from './types'

export interface UploadOptions {
  product: string
  version: string
  file: File
  name?: string
  platform: string
  role: 'installable' | 'extra'
  sha256?: string
  variant?: 'raw' | 'form'
  onProgress?: (loaded: number, total: number) => void
  signal?: AbortSignal
}

export function uploadArtifact(o: UploadOptions): Promise<Artifact | null> {
  const name = o.name ?? o.file.name
  const path = artifactUploadPath(o.product, o.version, name)
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    const variant = o.variant ?? 'raw'
    xhr.open(variant === 'raw' ? 'PUT' : 'POST', url(variant === 'raw' ? path : `${path}/form`))
    xhr.withCredentials = true
    xhr.setRequestHeader('Accept', 'application/json')
    const csrf = getCsrfToken()
    if (csrf) xhr.setRequestHeader('X-Hangar-CSRF', csrf)
    xhr.setRequestHeader('X-Hangar-Platform', o.platform || 'any')
    xhr.setRequestHeader('X-Hangar-Role', o.role)
    if (o.sha256) xhr.setRequestHeader('X-Hangar-SHA256', o.sha256)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) o.onProgress?.(e.loaded, e.total)
    }
    xhr.onerror = () =>
      reject(new ApiError(0, 'network', 'The upload was interrupted. Check your connection and try again.'))
    xhr.onabort = () => reject(new ApiError(0, 'aborted', 'The upload was cancelled.'))
    xhr.onload = () => {
      let body: unknown
      try {
        body = xhr.responseText ? JSON.parse(xhr.responseText) : undefined
      } catch {
        body = xhr.responseText
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        o.onProgress?.(o.file.size, o.file.size)
        resolve(body && typeof body === 'object' ? N.artifact(body) : null)
      } else {
        reject(errorFrom(xhr.status, body))
      }
    }
    o.signal?.addEventListener('abort', () => xhr.abort(), { once: true })
    if (variant === 'raw') {
      if (o.file.type) xhr.setRequestHeader('Content-Type', o.file.type)
      else xhr.setRequestHeader('Content-Type', 'application/octet-stream')
      xhr.send(o.file)
    } else {
      const fd = new FormData()
      fd.append('file', o.file, name)
      xhr.send(fd)
    }
  })
}
