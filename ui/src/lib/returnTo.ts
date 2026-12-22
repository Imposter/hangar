// SPDX-License-Identifier: MIT
/** Only same-origin paths are allowed as return_to (no `//host`, `/\host`, or schemes). */
export function safeReturnTo(v: string | null | undefined): string {
  if (!v || !v.startsWith('/') || v.startsWith('//') || v.startsWith('/\\') || /[\t\n\r]/.test(v)) return '/'
  if (v.startsWith('/sign-in')) return '/'
  return v
}
