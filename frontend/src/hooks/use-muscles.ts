import { useQuery } from "@tanstack/react-query"

import { useServices } from "@/services/context"

export const MUSCLES_QUERY_KEY = ["reference", "muscles"] as const

export function useMuscles() {
  const { referenceApi } = useServices()

  return useQuery({
    queryKey: MUSCLES_QUERY_KEY,
    queryFn: async () => (await referenceApi.apiReferenceMusclesGet()).muscles ?? [],
    staleTime: Infinity,
  })
}
