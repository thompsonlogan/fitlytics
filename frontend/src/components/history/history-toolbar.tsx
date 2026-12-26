import { DateRangePicker } from "@/components/history/date-range-picker"
import { FilmedToggle } from "@/components/history/filmed-toggle"
import { HistorySearch } from "@/components/history/history-search"
import { MuscleSelect } from "@/components/history/muscle-select"
import { SortControl } from "@/components/history/sort-control"
import type { HistoryTableState } from "@/components/history/use-history-table"
import { Button } from "@/components/ui/button"

export function HistoryToolbar({ history }: { history: HistoryTableState }) {
  return (
    <div className="mb-3 flex flex-wrap items-center gap-2">
      <HistorySearch value={history.search} onChange={history.setSearch} className="h-8 w-56" />
      <MuscleSelect
        muscles={history.muscles}
        value={history.muscle}
        onChange={history.setMuscle}
        className="w-36"
      />
      <DateRangePicker
        value={history.range}
        blockRange={history.blockRange}
        onChange={history.setRange}
      />
      <FilmedToggle value={history.filmed} onChange={history.setFilmed} />
      {history.isFiltered && (
        <Button variant="ghost" onClick={history.clearFilters}>
          Clear
        </Button>
      )}
      <SortControl
        orderBy={history.orderBy}
        order={history.order}
        setSort={history.setSort}
        className="ml-auto h-8"
      />
    </div>
  )
}
