import { keepPreviousData, useQuery, type QueryClient } from "@tanstack/react-query"

import { useServices } from "@/services/context"
import type { ApiHistoryGetRequest } from "@/services/generated"

export const HISTORY_QUERY_KEY = ["history"] as const

// Call after anything changes a logged set or its video: the save can land
// while History is loading or already on screen. Cancel first, because
// invalidating alone keeps waiting on a first load that predates the save.
export function refreshHistory(queryClient: QueryClient) {
  void queryClient.cancelQueries({ queryKey: HISTORY_QUERY_KEY })
  void queryClient.invalidateQueries({ queryKey: HISTORY_QUERY_KEY })
}

export function useHistory(params: ApiHistoryGetRequest) {
  const { historyApi } = useServices()

  return useQuery({
    queryKey: [...HISTORY_QUERY_KEY, params],
    queryFn: ({ signal }) => historyApi.apiHistoryGet(params, { signal }),
    // Sets and videos change on Today, so refetch on every visit.
    staleTime: 0,
    placeholderData: keepPreviousData,
  })
}
