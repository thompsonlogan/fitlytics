import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { kgToLbRounded } from "@/lib/units"
import type { HistoryEntry } from "@/services/generated"

type HistoryLogProps = {
  entries: HistoryEntry[]
  total: number
  isLoading: boolean
}

const dateFmt = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
})

function formatDate(iso?: string): string {
  if (!iso) return "—"
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? "—" : dateFmt.format(d)
}

function formatWeight(topLoadKg?: number): string {
  return topLoadKg == null ? "—" : `${kgToLbRounded(topLoadKg)} lb`
}

export function HistoryLog({ entries, total, isLoading }: HistoryLogProps) {
  if (isLoading) {
    return <p className="text-sm text-muted-foreground">Loading…</p>
  }

  if (entries.length === 0) {
    return (
      <div className="rounded-lg border border-dashed p-8 text-center">
        <p className="text-sm text-muted-foreground">No logged sets yet.</p>
      </div>
    )
  }

  return (
    <div className="rounded-lg border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Date</TableHead>
            <TableHead>Exercise</TableHead>
            <TableHead className="text-right">Sets</TableHead>
            <TableHead className="text-right">Reps</TableHead>
            <TableHead className="text-right">Weight</TableHead>
            <TableHead className="text-right">RPE</TableHead>
            <TableHead className="text-right">Video</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {entries.map((e) => (
            <TableRow key={e.id}>
              <TableCell className="text-muted-foreground">{formatDate(e.date)}</TableCell>
              <TableCell className="font-medium">{e.exercise ?? "—"}</TableCell>
              <TableCell className="text-right tabular-nums">{e.sets ?? 0}</TableCell>
              <TableCell className="text-right tabular-nums">{e.reps ?? "—"}</TableCell>
              <TableCell className="text-right tabular-nums">{formatWeight(e.topLoadKg)}</TableCell>
              <TableCell className="text-right tabular-nums">{e.topRpe ?? "—"}</TableCell>
              <TableCell className="text-right tabular-nums">
                {e.videos && e.videos.length > 0 ? e.videos.length : "—"}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <p className="border-t px-3 py-2 text-xs text-muted-foreground">
        Showing {entries.length} of {total}
      </p>
    </div>
  )
}
