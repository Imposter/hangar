// SPDX-License-Identifier: MIT
/// <reference lib="webworker" />
import { handleHashRequest, type HashRequest } from './protocol'

const scope = self as unknown as DedicatedWorkerGlobalScope
scope.onmessage = (e: MessageEvent<HashRequest>) => {
  void handleHashRequest(e.data, (m) => scope.postMessage(m))
}
