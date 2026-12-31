import { VideoCell } from "@/components/workout/video-cell"
import type { HistoryEntry } from "@/services/generated"

type HistoryVideoCellProps = {
  entry: HistoryEntry
  onOpen: (entry: HistoryEntry) => void
}

export function HistoryVideoCell({ entry, onOpen }: HistoryVideoCellProps) {
  const filmed = entry.videos?.length ?? 0
  if (filmed === 0) return <span className="text-muted-foreground">—</span>

  return (
    <VideoCell
      filmedCount={filmed}
      totalSets={entry.sets ?? filmed}
      firstFilmedSet={entry.videos?.[0].setIndex ?? 0}
      exerciseName={entry.exercise ?? ""}
      onOpen={() => onOpen(entry)}
    />
  )
}
