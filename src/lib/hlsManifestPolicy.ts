import type { LoadPolicy } from "hls.js";

// V2 can return 425 while the first EVENT playlist is being published.
// Retry the same session, keeping ordinary network failures at one retry.
export const hlsManifestPolicy: LoadPolicy = {
  default: {
    maxTimeToFirstByteMs: Infinity,
    maxLoadTimeMs: 20_000,
    timeoutRetry: { maxNumRetry: 1, retryDelayMs: 0, maxRetryDelayMs: 0 },
    errorRetry: {
      maxNumRetry: 3,
      retryDelayMs: 400,
      maxRetryDelayMs: 1600,
      shouldRetry: (config, count, _timeout, response, retry) =>
        response?.code === 425 ? count < (config?.maxNumRetry ?? 0) : retry && count < 1,
    },
  },
};
