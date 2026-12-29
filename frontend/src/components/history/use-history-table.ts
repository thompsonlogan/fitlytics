import { useRef, useState } from "react"

import { useHistory } from "@/hooks/use-history"
import { useMuscles } from "@/hooks/use-muscles"
import { usePrograms } from "@/hooks/use-programs"
import { ALL_TIME, currentBlockRange, type HistoryRange } from "@/lib/history-range"
import type {
  ApiHistoryGetOrderByEnum,
  ApiHistoryGetOrderEnum,
  HistoryEntry,
} from "@/services/generated"

const SEARCH_DEBOUNCE_MS = 250

type Query = {
  q: string
  muscle: string | null
  filmed: boolean
  range: HistoryRange
  orderBy: ApiHistoryGetOrderByEnum
  order: ApiHistoryGetOrderEnum
  limit: number
  offset: number
}

const NO_FILTERS = { q: "", muscle: null, filmed: false, range: ALL_TIME }

const DEFAULT_QUERY: Query = {
  ...NO_FILTERS,
  orderBy: "date",
  order: "desc",
  limit: 15,
  offset: 0,
}

// useHistoryTable is the History page's behavior: filter/sort/page state plus
// the fetch. Desktop and phone sections both render from what it returns.
export function useHistoryTable() {
  const [query, setQuery] = useState<Query>(DEFAULT_QUERY)
  const [search, setSearchText] = useState("")
  const [openEntry, setOpenEntry] = useState<HistoryEntry | null>(null)
  const debounce = useRef<ReturnType<typeof setTimeout>>(undefined)

  const { data, isLoading, isError, isFetching, isPlaceholderData, refetch } = useHistory({
    q: query.q || undefined,
    muscle: query.muscle ?? undefined,
    filmed: query.filmed || undefined,
    from: query.range.from,
    to: query.range.to,
    orderBy: query.orderBy,
    order: query.order,
    limit: query.limit,
    offset: query.offset,
  })
  const { data: muscles } = useMuscles()
  const { data: programs } = usePrograms()

  // The log can shrink below the current page; fall back to the last one.
  if (data && !isFetching && !isPlaceholderData && query.offset > 0) {
    const total = data.total ?? 0
    if (query.offset >= total) {
      const lastPage = Math.max(0, Math.ceil(total / query.limit) - 1)
      setQuery({ ...query, offset: lastPage * query.limit })
    }
  }

  // Anything but a page step changes which rows match, so it returns to page 1.
  const update = (patch: Partial<Omit<Query, "offset">>) =>
    setQuery((prev) => ({ ...prev, ...patch, offset: 0 }))

  const setSearch = (text: string) => {
    setSearchText(text)
    clearTimeout(debounce.current)
    debounce.current = setTimeout(() => update({ q: text.trim() }), SEARCH_DEBOUNCE_MS)
  }

  const clearFilters = () => {
    clearTimeout(debounce.current)
    setSearchText("")
    update(NO_FILTERS)
  }

  const filterCount =
    Number(query.muscle != null) + Number(query.filmed) + Number(query.range.preset !== "all")

  return {
    entries: data?.entries ?? [],
    total: data?.total ?? 0,
    isLoading,
    isError,
    isFetching,
    isStale: isPlaceholderData,
    refetch,

    ...query,
    search,
    filterCount,
    isFiltered: filterCount > 0 || query.q !== "",

    muscles: muscles ?? [],
    blockRange: currentBlockRange(programs),

    openEntry,
    openVideos: setOpenEntry,
    closeVideos: () => setOpenEntry(null),

    setSearch,
    clearFilters,
    setMuscle: (muscle: string | null) => update({ muscle }),
    setFilmed: (filmed: boolean) => update({ filmed }),
    setRange: (range: HistoryRange) => update({ range }),
    setSort: (orderBy: Query["orderBy"], order: Query["order"]) => update({ orderBy, order }),
    setLimit: (limit: number) => update({ limit }),
    setOffset: (offset: number) => setQuery((prev) => ({ ...prev, offset })),
  }
}

export type HistoryTableState = ReturnType<typeof useHistoryTable>
