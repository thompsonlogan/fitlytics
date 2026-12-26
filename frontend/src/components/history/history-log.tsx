import { HistoryEmpty } from "@/components/history/history-empty"
import { HistoryTable } from "@/components/history/history-table"
import { MobileLiftCard } from "@/components/history/mobile-lift-card"
import type { HistoryTableState } from "@/components/history/use-history-table"
import { Skeleton } from "@/components/ui/skeleton"
import { useIsMobile } from "@/hooks/use-is-mobile"
import { cn } from "@/lib/utils"

const SKELETON_ROWS = Array.from({ length: 8 }, (_, i) => i)

export function HistoryLog({ history }: { history: HistoryTableState }) {
  const isMobile = useIsMobile()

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
      {isMobile ? (
        <ul className="flex flex-col gap-2">
          {history.entries.map((entry) => (
            <MobileLiftCard key={entry.id} entry={entry} onOpenVideos={history.openVideos} />
          ))}
        </ul>
      ) : (
        <HistoryTable entries={history.entries} onOpenVideos={history.openVideos} />
      )}
    </div>
  )
}
