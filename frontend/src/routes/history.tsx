import { RotateCw } from "lucide-react"

import { HistoryFilters } from "@/components/history/history-filters"
import { HistoryLog } from "@/components/history/history-log"
import { HistoryPager } from "@/components/history/history-pager"
import { HistoryVideoDialog } from "@/components/history/history-video-dialog"
import { useHistoryTable } from "@/components/history/use-history-table"
import { Button } from "@/components/ui/button"

export function HistoryPage() {
  const history = useHistoryTable()

  return (
    <main className="min-h-0 flex-1 overflow-y-auto px-3.5 pt-4 pb-[calc(5rem+env(safe-area-inset-bottom))] md:px-6 md:py-6">
      <div className="mx-auto w-full max-w-6xl">
        <header className="mb-4">
          <h1 className="text-xl font-semibold tracking-tight">History</h1>
          <p className="text-sm text-muted-foreground">Your training log — every logged lift.</p>
        </header>

        <HistoryFilters history={history} />

        {history.isError ? (
          <div className="flex max-w-sm flex-col items-start gap-3">
            <p className="text-sm text-muted-foreground">
              We couldn't load your history. This is usually temporary — give it another try.
            </p>
            <Button variant="outline" size="sm" onClick={() => void history.refetch()}>
              <RotateCw />
              Try again
            </Button>
          </div>
        ) : (
          <>
            <HistoryLog history={history} />
            <HistoryPager
              total={history.total}
              limit={history.limit}
              offset={history.offset}
              isFetching={history.isFetching}
              onLimitChange={history.setLimit}
              onOffsetChange={history.setOffset}
            />
          </>
        )}
      </div>

      {history.openEntry && (
        <HistoryVideoDialog entry={history.openEntry} onClose={history.closeVideos} />
      )}
    </main>
  )
}
