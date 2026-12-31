import { useState } from "react"

import { SlidersHorizontal } from "lucide-react"

import { DateRangePicker } from "@/components/history/date-range-picker"
import { FilmedToggle } from "@/components/history/filmed-toggle"
import { HistorySearch } from "@/components/history/history-search"
import { MuscleSelect } from "@/components/history/muscle-select"
import { SortControl } from "@/components/history/sort-control"
import type { HistoryTableState } from "@/components/history/use-history-table"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"

const FIELD = "flex flex-col gap-1.5 text-xs font-medium text-muted-foreground"

export function MobileHistoryToolbar({ history }: { history: HistoryTableState }) {
  const [open, setOpen] = useState(false)
  const { filterCount } = history

  return (
    <div className="mb-3 flex gap-2">
      <HistorySearch
        value={history.search}
        onChange={history.setSearch}
        className="h-11 min-w-0 flex-1"
      />
      <Button
        variant="outline"
        aria-label={filterCount > 0 ? `Filters, ${filterCount} active` : "Filters"}
        onClick={() => setOpen(true)}
        className="h-11 px-3.5"
      >
        <SlidersHorizontal />
        {filterCount > 0 && <span className="tabular-nums">{filterCount}</span>}
      </Button>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent layout="sheet">
          <DialogHeader className="px-4 pt-2.5 pb-4">
            <DialogTitle>Filter and sort</DialogTitle>
            <DialogDescription className="sr-only">
              Changes apply to your log right away.
            </DialogDescription>
          </DialogHeader>

          <DialogBody>
            <div className={FIELD}>
              Sort by
              <SortControl
                orderBy={history.orderBy}
                order={history.order}
                setSort={history.setSort}
                className="h-11 text-foreground"
              />
            </div>
            <div className={FIELD}>
              Muscle
              <MuscleSelect
                muscles={history.muscles}
                value={history.muscle}
                onChange={history.setMuscle}
                className="h-11 text-foreground"
              />
            </div>
            <div className={FIELD}>
              Dates
              <DateRangePicker
                value={history.range}
                blockRange={history.blockRange}
                onChange={history.setRange}
                className="h-11 text-foreground"
              />
            </div>
            <FilmedToggle
              value={history.filmed}
              onChange={history.setFilmed}
              className="h-11 shrink-0"
            />
          </DialogBody>

          <div className="flex gap-2 border-t bg-muted/50 px-4 pt-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))]">
            <Button
              variant="outline"
              disabled={!history.isFiltered}
              onClick={history.clearFilters}
              className="h-11 flex-1"
            >
              Clear
            </Button>
            <Button onClick={() => setOpen(false)} className="h-11 flex-1">
              Show {history.total} {history.total === 1 ? "lift" : "lifts"}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  )
}
