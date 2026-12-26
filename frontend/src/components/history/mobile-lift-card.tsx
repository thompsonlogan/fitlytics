import { HistoryVideoCell } from "@/components/history/history-video-cell"
import { RpeValue } from "@/components/history/rpe-value"
import { formatLoad, formatLogDate } from "@/lib/history-format"
import type { HistoryEntry } from "@/services/generated"

type MobileLiftCardProps = {
  entry: HistoryEntry
  onOpenVideos: (entry: HistoryEntry) => void
}

export function MobileLiftCard({ entry, onOpenVideos }: MobileLiftCardProps) {
  const stats = [
    ["Sets", entry.sets ?? 0],
    ["Reps", entry.reps ?? "—"],
    ["Weight", formatLoad(entry.topLoadKg)],
    ["RPE", <RpeValue key="rpe" value={entry.topRpe} />],
  ] as const

  return (
    <li className="rounded-md border bg-background px-3 py-2.5">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <div className="text-sm font-semibold tracking-tight">{entry.exercise}</div>
          <div className="mt-0.5 text-[0.6875rem] text-muted-foreground">
            {[formatLogDate(entry.date), entry.sessionName].filter(Boolean).join(" · ")}
          </div>
        </div>
        {entry.videos?.length ? <HistoryVideoCell entry={entry} onOpen={onOpenVideos} /> : null}
      </div>
      <dl className="mt-2.5 grid grid-cols-4">
        {stats.map(([label, value]) => (
          <div key={label}>
            <dt className="text-[0.625rem] font-medium tracking-wider text-muted-foreground uppercase">
              {label}
            </dt>
            <dd className="text-[0.8125rem] font-medium tabular-nums">{value}</dd>
          </div>
        ))}
      </dl>
    </li>
  )
}
