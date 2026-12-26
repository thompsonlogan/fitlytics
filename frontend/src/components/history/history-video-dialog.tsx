import { useState } from "react"

import { RotateCw } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { useSessionVideos } from "@/hooks/use-set-videos"
import { formatLoad, formatLogDate } from "@/lib/history-format"
import type { HistoryEntry } from "@/services/generated"

type HistoryVideoDialogProps = {
  entry: HistoryEntry
  onClose: () => void
}

const MEDIA = "aspect-[4/3] max-h-80 w-full rounded-md md:aspect-video"

// Read-only review of an entry's filmed sets. The entry says which sets were
// filmed; the session's video list supplies their short-lived playback URLs.
export function HistoryVideoDialog({ entry, onClose }: HistoryVideoDialogProps) {
  const clips = entry.videos ?? []
  const [clipId, setClipId] = useState(clips[0]?.id)
  const [failedUrl, setFailedUrl] = useState<string | null>(null)
  const { data: videos, isFetching, refetch } = useSessionVideos(entry.sessionId)

  const clip = clips.find((c) => c.id === clipId)
  if (!clip) return null

  const setLabel = `Set ${(clip.setIndex ?? 0) + 1}`
  const url = videos?.find((v) => v.id === clip.id)?.playbackUrl
  const playable = url != null && url !== failedUrl

  const retry = () => {
    setFailedUrl(null)
    void refetch()
  }

  const stats = [
    ["Set", (clip.setIndex ?? 0) + 1],
    ["Reps", clip.reps ?? "—"],
    ["Load", formatLoad(clip.loadKg)],
    ["RPE", clip.rpe ?? "—"],
  ]

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent layout="sheet" className="md:max-w-lg">
        <DialogHeader className="px-4 pt-2.5 pb-4 md:p-0">
          <DialogTitle className="pr-10">{entry.exercise}</DialogTitle>
          <DialogDescription>
            {[formatLogDate(entry.date), entry.sessionName].filter(Boolean).join(" · ")}
          </DialogDescription>
        </DialogHeader>

        <DialogBody className="pb-[calc(1rem+env(safe-area-inset-bottom))]">
          {playable ? (
            <video
              key={url}
              src={url}
              controls
              playsInline
              preload="metadata"
              aria-label={`${entry.exercise}, ${setLabel} video`}
              onError={() => setFailedUrl(url)}
              className={`${MEDIA} bg-black`}
            >
              <track kind="captions" />
            </video>
          ) : isFetching ? (
            <Skeleton className={MEDIA} role="status" aria-label="Loading video" />
          ) : (
            <div
              className={`${MEDIA} flex flex-col items-center justify-center gap-2.5 border bg-muted/40 p-6 text-center text-[0.8125rem] text-muted-foreground`}
            >
              <span>
                This clip couldn't be played. Its link may have expired, or this browser may not
                support the format.
              </span>
              <Button size="sm" variant="outline" onClick={retry}>
                <RotateCw />
                Try again
              </Button>
            </div>
          )}

          {clips.length > 1 && (
            <ToggleGroup
              variant="outline"
              size="sm"
              value={[clip.id!]}
              onValueChange={([next]: string[]) => {
                if (next) setClipId(next)
              }}
              aria-label="Filmed sets"
              className="flex-wrap"
            >
              {clips.map((c) => (
                <ToggleGroupItem key={c.id} value={c.id!} className="h-11 px-3.5 md:h-8 md:px-3">
                  Set {(c.setIndex ?? 0) + 1}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          )}

          <dl className="grid grid-cols-4 rounded-md border">
            {stats.map(([label, value]) => (
              <div key={label} className="border-l px-3 py-2 first:border-l-0">
                <dt className="text-[0.6875rem] tracking-wider text-muted-foreground uppercase">
                  {label}
                </dt>
                <dd className="mt-0.5 font-medium tabular-nums">{value}</dd>
              </div>
            ))}
          </dl>

          {clip.note && (
            <div className="rounded-md border bg-muted/40 px-3 py-2">
              <h3 className="text-[0.6875rem] tracking-wider text-muted-foreground uppercase">
                Your note
              </h3>
              <p className="mt-0.5 text-[0.8125rem] whitespace-pre-wrap">{clip.note}</p>
            </div>
          )}
        </DialogBody>
      </DialogContent>
    </Dialog>
  )
}
