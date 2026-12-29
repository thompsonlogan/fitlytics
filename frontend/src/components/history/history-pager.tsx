import { ChevronLeft, ChevronRight } from "lucide-react"

import { OptionMenu } from "@/components/history/option-menu"
import { Button } from "@/components/ui/button"

type HistoryPagerProps = {
  total: number
  limit: number
  offset: number
  // The total belongs to the previous query, so it can't say what comes next.
  isStale: boolean
  onLimitChange: (limit: number) => void
  onOffsetChange: (offset: number) => void
}

const PAGE_SIZES = [10, 15, 25, 50, 100].map((n) => ({ value: n, label: String(n) }))

export function HistoryPager({
  total,
  limit,
  offset,
  isStale,
  onLimitChange,
  onOffsetChange,
}: HistoryPagerProps) {
  if (total === 0) return null

  const first = Math.min(offset + 1, total)
  const last = Math.min(offset + limit, total)

  return (
    <nav
      aria-label="Pagination"
      className="mt-3 flex items-center gap-2 text-xs text-muted-foreground"
    >
      <span className="hidden md:inline">Rows per page</span>
      <OptionMenu
        label="Rows per page"
        value={limit}
        options={PAGE_SIZES}
        onChange={onLimitChange}
        className="h-11 text-xs md:h-7"
      />
      <span className="ml-auto tabular-nums">
        {first}–{last} of {total}
      </span>
      <Button
        variant="outline"
        size="icon-sm"
        aria-label="Previous page"
        disabled={offset === 0}
        onClick={() => onOffsetChange(Math.max(0, offset - limit))}
        className="size-11 md:size-7"
      >
        <ChevronLeft />
      </Button>
      <Button
        variant="outline"
        size="icon-sm"
        aria-label="Next page"
        disabled={isStale || last >= total}
        onClick={() => onOffsetChange(offset + limit)}
        className="size-11 md:size-7"
      >
        <ChevronRight />
      </Button>
    </nav>
  )
}
