import { keepPreviousData, useQuery } from "@tanstack/react-query"

import { useServices } from "@/services/context"
import type { ApiHistoryGetRequest } from "@/services/generated"

export const HISTORY_QUERY_KEY = "history"

export type HistoryParams = ApiHistoryGetRequest

export function useHistory(params: HistoryParams) {
  const { historyApi } = useServices()

  return useQuery({
    queryKey: [HISTORY_QUERY_KEY, params],
    queryFn: () => historyApi.apiHistoryGet(params),
    staleTime: 60 * 1000,
    placeholderData: keepPreviousData,
  })
}
