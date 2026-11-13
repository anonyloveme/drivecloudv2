/**
 * Shared TanStack Query client.
 *
 * Exported so non-component code (e.g. the module-level upload queue) can
 * invalidate caches without access to a component setup context via
 * useQueryClient().
 */
import { QueryClient } from '@tanstack/vue-query'

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      retry: 1,
    },
  },
})
