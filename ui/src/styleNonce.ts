// SPDX-License-Identifier: MIT
//
// As in Gatehouse: if the server hands the page a nonce for <style> elements (in
// <meta name="hangar-style-nonce"> and its CSP), the components that add one at runtime
// (Radix's scroll lock for dialogs, sheets and menus) take it from get-nonce. That lets a
// CSP drop 'unsafe-inline' from style-src. Imported first, before anything renders.
import { setNonce } from 'get-nonce'

const nonce = document.querySelector<HTMLMetaElement>('meta[name="hangar-style-nonce"]')?.content
if (nonce) setNonce(nonce)
