import { useState } from "react"

import { CalendarDays } from "lucide-react"
import type { DateRange } from "react-day-picker"

import { Button } from "@/components/ui/button"
import { Calendar } from "@/components/ui/calendar"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { ALL_TIME, endOfDay, logDateFormat, type HistoryRange } from "@/lib/history"
import { cn } from "@/lib/utils"

type DateRangePickerProps = {
  value: HistoryRange
  // The current training block's dates; null hides the preset.
  blockRange: HistoryRange | null
  onChange: (range: HistoryRange) => void
  className?: string
}

const PRESET_LABELS = {
  all: "All time",
  "30d": "Last 30 days",
  "90d": "Last 90 days",
  block: "This block",
}

function rangeLabel({ preset, from, to }: HistoryRange): string {
  if (preset !== "custom") return PRESET_LABELS[preset]
  return from && to ? logDateFormat.formatRange(from, to) : "Custom"
}

// The last n calendar days, today included.
function lastDays(n: 30 | 90): HistoryRange {
  const now = new Date()
  const from = new Date(now.getFullYear(), now.getMonth(), now.getDate() - (n - 1))
  return { preset: `${n}d`, from, to: endOfDay(now) }
}

export function DateRangePicker({ value, blockRange, onChange, className }: DateRangePickerProps) {
  const [open, setOpen] = useState(false)
  // Holds the first click of a range until the second completes it.
  const [draft, setDraft] = useState<DateRange>()

  const presets = [ALL_TIME, lastDays(30), lastDays(90), ...(blockRange ? [blockRange] : [])]

  const pick = (range: HistoryRange) => {
    onChange(range)
    setDraft(undefined)
    setOpen(false)
  }

  const handleSelect = (range: DateRange | undefined) => {
    if (range?.from && range.to) {
      pick({ preset: "custom", from: range.from, to: endOfDay(range.to) })
    } else {
      setDraft(range)
    }
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        setDraft(undefined)
      }}
    >
      <PopoverTrigger
        aria-label={`Date range: ${rangeLabel(value)}`}
        render={
          <Button
            variant="outline"
            className={cn("justify-start gap-1.5 font-normal", className)}
          />
        }
      >
        <CalendarDays className="size-3.5 text-muted-foreground" />
        <span className="truncate">{rangeLabel(value)}</span>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-auto max-w-[calc(100vw-2rem)]">
        <div className="grid grid-cols-2 gap-1.5">
          {presets.map((p) => (
            <Button
              key={p.preset}
              size="sm"
              variant={p.preset === value.preset ? "secondary" : "outline"}
              aria-pressed={p.preset === value.preset}
              onClick={() => pick(p)}
            >
              {rangeLabel(p)}
            </Button>
          ))}
        </div>
        <Calendar
          mode="range"
          resetOnSelect
          defaultMonth={value.from}
          selected={draft ?? (value.from && { from: value.from, to: value.to })}
          onSelect={handleSelect}
          disabled={{ after: new Date() }}
          className="mx-auto p-0"
        />
      </PopoverContent>
    </Popover>
  )
}
