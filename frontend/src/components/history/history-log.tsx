import { HistoryEmpty } from "@/components/history/history-empty"
import { HistoryTable } from "@/components/history/history-table"
import type { HistoryTableState } from "@/components/history/use-history-table"
import { Skeleton } from "@/components/ui/skeleton"
import { cn } from "@/lib/utils"

const SKELETON_ROWS = Array.from({ length: 8 }, (_, i) => i)

export function HistoryLog({ history }: { history: HistoryTableState }) {
  if (history.isLoading) {
    return (
      <div className="flex flex-col gap-2" role="status" aria-label="Loading history">
        {SKELETON_ROWS.map((i) => (
          <Skeleton key={i} className="h-11 w-full" />
        ))}
      </div>
    )
  }

  if (history.total === 0) {
    return <HistoryEmpty isFiltered={history.isFiltered} onClear={history.clearFilters} />
  }

  return (
    <div
      aria-busy={history.isStale}
      className={cn("transition-opacity", history.isStale && "opacity-60")}
    >
      <HistoryTable entries={history.entries} onOpenVideos={history.openVideos} />
    </div>
  )
}
