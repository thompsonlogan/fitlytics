import { useQuery } from "@tanstack/react-query"

import { useServices } from "@/services/context"

// Program summaries only; useWorkoutProgram loads a full tree.
export function usePrograms() {
  const { programsApi } = useServices()

  return useQuery({
    queryKey: ["programs"],
    queryFn: () => programsApi.apiProgramsGet(),
    staleTime: 5 * 60 * 1000,
  })
}
