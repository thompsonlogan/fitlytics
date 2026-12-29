import { keepPreviousData, useQuery } from "@tanstack/react-query"

import { useServices } from "@/services/context"
import type { ApiHistoryGetRequest } from "@/services/generated"

// Prefix of every history query. Whatever changes a logged set or its video
// invalidates it, since the save can land after History has already loaded.
export const HISTORY_QUERY_KEY = ["history"] as const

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
