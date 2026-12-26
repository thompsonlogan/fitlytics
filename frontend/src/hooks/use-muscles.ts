import { useQuery } from "@tanstack/react-query"

import { useServices } from "@/services/context"

export function useMuscles() {
  const { referenceApi } = useServices()

  return useQuery({
    queryKey: ["muscles"],
    queryFn: async () => (await referenceApi.apiReferenceMusclesGet()).muscles ?? [],
    staleTime: Infinity,
  })
}
