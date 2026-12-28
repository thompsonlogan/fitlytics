import {
  createColumnHelper,
  flexRender,
  getCoreRowModel,
  useReactTable,
} from "@tanstack/react-table"

import { HistoryVideoCell } from "@/components/history/history-video-cell"
import { RpeValue } from "@/components/history/rpe-value"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { formatLoad, formatLogDate } from "@/lib/history-format"
import { cn } from "@/lib/utils"
import type { HistoryEntry } from "@/services/generated"

type HistoryTableProps = {
  entries: HistoryEntry[]
  onOpenVideos: (entry: HistoryEntry) => void
}

type HistoryTableMeta = Pick<HistoryTableProps, "onOpenVideos">

const columnHelper = createColumnHelper<HistoryEntry>()

const COLUMNS = [
  columnHelper.accessor("date", {
    header: "Date",
    cell: (info) => <span className="text-muted-foreground">{formatLogDate(info.getValue())}</span>,
  }),
  columnHelper.accessor("exercise", {
    header: "Exercise",
    cell: ({ row: { original: e } }) => (
      <>
        <span className="font-medium">{e.exercise}</span>
        {e.sessionName && <span className="text-xs text-muted-foreground"> · {e.sessionName}</span>}
      </>
    ),
  }),
  columnHelper.accessor("sets", { header: "Sets" }),
  columnHelper.accessor("reps", { header: "Reps", cell: (info) => info.getValue() ?? "—" }),
  columnHelper.accessor("topLoadKg", {
    header: "Weight",
    cell: (info) => formatLoad(info.getValue()),
  }),
  columnHelper.accessor("topRpe", {
    header: "RPE",
    cell: (info) => <RpeValue value={info.getValue()} />,
  }),
  columnHelper.display({
    id: "video",
    header: "Video",
    cell: ({ row, table }) => (
      <HistoryVideoCell
        entry={row.original}
        onOpen={(table.options.meta as HistoryTableMeta).onOpenVideos}
      />
    ),
  }),
]

const LEFT_ALIGNED = new Set(["date", "exercise"])

export function HistoryTable({ entries, onOpenVideos }: HistoryTableProps) {
  // eslint-disable-next-line react-hooks/incompatible-library
  const table = useReactTable({
    data: entries,
    columns: COLUMNS,
    getCoreRowModel: getCoreRowModel(),
    meta: { onOpenVideos } satisfies HistoryTableMeta,
  })

  return (
    <div className="overflow-hidden rounded-lg border">
      <Table className="text-[0.8125rem]">
        <TableHeader>
          {table.getHeaderGroups().map((group) => (
            <TableRow key={group.id} className="hover:bg-transparent">
              {group.headers.map((header) => (
                <TableHead
                  key={header.id}
                  className={cn(
                    "h-9 px-3 text-[0.6875rem] tracking-wider text-muted-foreground uppercase",
                    !LEFT_ALIGNED.has(header.column.id) && "text-right"
                  )}
                >
                  {flexRender(header.column.columnDef.header, header.getContext())}
                </TableHead>
              ))}
            </TableRow>
          ))}
        </TableHeader>
        <TableBody>
          {table.getRowModel().rows.map((row) => (
            <TableRow key={row.id}>
              {row.getVisibleCells().map((cell) => (
                <TableCell
                  key={cell.id}
                  className={cn(
                    "px-3 tabular-nums",
                    !LEFT_ALIGNED.has(cell.column.id) && "text-right"
                  )}
                >
                  {flexRender(cell.column.columnDef.cell, cell.getContext())}
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
