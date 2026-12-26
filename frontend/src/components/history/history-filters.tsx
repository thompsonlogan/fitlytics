import { HistoryToolbar } from "@/components/history/history-toolbar"
import { MobileHistoryToolbar } from "@/components/history/mobile-history-toolbar"
import type { HistoryTableState } from "@/components/history/use-history-table"
import { useIsMobile } from "@/hooks/use-is-mobile"

export function HistoryFilters({ history }: { history: HistoryTableState }) {
  const Toolbar = useIsMobile() ? MobileHistoryToolbar : HistoryToolbar
  return <Toolbar history={history} />
}
