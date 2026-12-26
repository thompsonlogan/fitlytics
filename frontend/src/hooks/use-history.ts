import { keepPreviousData, useQuery } from "@tanstack/react-query"

import { useServices } from "@/services/context"
import type { ApiHistoryGetRequest } from "@/services/generated"

export function useHistory(params: ApiHistoryGetRequest) {
  const { historyApi } = useServices()

  return useQuery({
    queryKey: ["history", params],
    queryFn: () => historyApi.apiHistoryGet(params),
    // Sets and videos change on Today, so refetch on every visit.
    staleTime: 0,
    placeholderData: keepPreviousData,
  })
}
