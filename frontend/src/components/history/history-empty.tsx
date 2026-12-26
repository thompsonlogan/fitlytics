import { History } from "lucide-react"

import { Button } from "@/components/ui/button"

type HistoryEmptyProps = {
  isFiltered: boolean
  onClear: () => void
}

export function HistoryEmpty({ isFiltered, onClear }: HistoryEmptyProps) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed px-6 py-14 text-center">
      <div className="mb-1 flex size-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
        <History className="size-[1.125rem]" />
      </div>
      <h2 className="text-[0.9375rem] font-semibold">
        {isFiltered ? "No lifts match" : "No logged lifts yet"}
      </h2>
      <p className="max-w-72 text-[0.8125rem] text-muted-foreground">
        {isFiltered
          ? "Nothing in your log fits these filters."
          : "Log a set in Today and it will show up here."}
      </p>
      {isFiltered && (
        <Button variant="outline" size="sm" onClick={onClear} className="mt-1">
          Clear filters
        </Button>
      )}
    </div>
  )
}
