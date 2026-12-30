import { keepPreviousData, useQuery, type QueryClient } from "@tanstack/react-query"

import { useServices } from "@/services/context"
import type { ApiHistoryGetRequest } from "@/services/generated"

export const HISTORY_QUERY_KEY = ["history"] as const

export function refreshHistory(queryClient: QueryClient) {
  void queryClient.cancelQueries({ queryKey: HISTORY_QUERY_KEY })
  void queryClient.invalidateQueries({ queryKey: HISTORY_QUERY_KEY })
}

export function useHistory(params: ApiHistoryGetRequest) {
  const { historyApi } = useServices()

  return useQuery({
    queryKey: [...HISTORY_QUERY_KEY, params],
    queryFn: ({ signal }) => historyApi.apiHistoryGet(params, { signal }),
    staleTime: 0,
    placeholderData: keepPreviousData,
  })
}
