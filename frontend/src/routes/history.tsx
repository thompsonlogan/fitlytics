import { useState } from "react"

import { RotateCw } from "lucide-react"

import { Button } from "@/components/ui/button"
import { HistoryLog } from "@/components/history/history-log"
import { useHistory, type HistoryParams } from "@/hooks/use-history"

const DEFAULT_PARAMS: HistoryParams = { orderBy: "date", order: "desc", limit: 25, offset: 0 }

export function HistoryPage() {
  const [params] = useState<HistoryParams>(DEFAULT_PARAMS)
  const { data, isLoading, isError, refetch } = useHistory(params)

  return (
    <main className="min-h-0 overflow-y-auto px-4 py-6 md:px-6">
      <div className="mx-auto w-full max-w-6xl">
        <header className="mb-4">
          <h1 className="text-xl font-semibold tracking-tight">History</h1>
          <p className="text-sm text-muted-foreground">Your training log — every logged lift.</p>
        </header>

        {isError ? (
          <div className="flex max-w-sm flex-col items-start gap-3">
            <p className="text-sm text-muted-foreground">
              We couldn't load your history. This is usually temporary — give it another try.
            </p>
            <Button variant="outline" size="sm" onClick={() => void refetch()}>
              <RotateCw />
              Try again
            </Button>
          </div>
        ) : (
          <HistoryLog
            entries={data?.entries ?? []}
            total={data?.total ?? 0}
            isLoading={isLoading || !data}
          />
        )}
      </div>
    </main>
  )
}
