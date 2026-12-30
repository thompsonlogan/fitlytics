import { HistoryVideoCell } from "@/components/history/history-video-cell"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { formatLoad, formatLogDate } from "@/lib/history"
import type { HistoryEntry } from "@/services/generated"

type HistoryTableProps = {
  entries: HistoryEntry[]
  onOpenVideos: (entry: HistoryEntry) => void
}

const HEAD = "h-9 px-3 text-[0.6875rem] tracking-wider text-muted-foreground uppercase"
const NUMBER = "px-3 text-right tabular-nums"

export function HistoryTable({ entries, onOpenVideos }: HistoryTableProps) {
  return (
    <div className="overflow-hidden rounded-lg border">
      <Table className="text-[0.8125rem]">
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead className={HEAD}>Date</TableHead>
            <TableHead className={HEAD}>Exercise</TableHead>
            {["Sets", "Reps", "Weight", "RPE", "Video"].map((label) => (
              <TableHead key={label} className={`${HEAD} text-right`}>
                {label}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {entries.map((entry) => (
            <TableRow key={entry.id}>
              <TableCell className="px-3 text-muted-foreground tabular-nums">
                {formatLogDate(entry.date)}
              </TableCell>
              <TableCell className="px-3">
                <span className="font-medium">{entry.exercise}</span>
                {entry.sessionName && (
                  <span className="text-xs text-muted-foreground"> · {entry.sessionName}</span>
                )}
              </TableCell>
              <TableCell className={NUMBER}>{entry.sets}</TableCell>
              <TableCell className={NUMBER}>{entry.reps ?? "—"}</TableCell>
              <TableCell className={NUMBER}>{formatLoad(entry.topLoadKg)}</TableCell>
              <TableCell className={NUMBER}>{entry.topRpe ?? "—"}</TableCell>
              <TableCell className={NUMBER}>
                <HistoryVideoCell entry={entry} onOpen={onOpenVideos} />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
