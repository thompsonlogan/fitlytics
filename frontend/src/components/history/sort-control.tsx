import { ArrowDown, ArrowUp } from "lucide-react"

import { OptionMenu } from "@/components/history/option-menu"
import type { HistoryTableState } from "@/components/history/use-history-table"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

type SortControlProps = Pick<HistoryTableState, "orderBy" | "order" | "setSort"> & {
  className?: string
}

const FIELDS: { value: HistoryTableState["orderBy"]; label: string }[] = [
  { value: "date", label: "Date" },
  { value: "weight", label: "Weight" },
  { value: "exercise", label: "Exercise" },
]

export function SortControl({ orderBy, order, setSort, className }: SortControlProps) {
  const asc = order === "asc"
  const Arrow = asc ? ArrowUp : ArrowDown

  return (
    <div className={cn("flex gap-1", className)}>
      <OptionMenu
        label="Sort by"
        value={orderBy}
        options={FIELDS}
        // Names read A→Z; dates and weights most useful newest/heaviest first.
        onChange={(field) => setSort(field, field === "exercise" ? "asc" : "desc")}
        className="h-[inherit] flex-1"
      />
      <Button
        variant="outline"
        size="icon"
        aria-label={asc ? "Ascending. Switch to descending" : "Descending. Switch to ascending"}
        onClick={() => setSort(orderBy, asc ? "desc" : "asc")}
        className="h-[inherit]"
      >
        <Arrow />
      </Button>
    </div>
  )
}
