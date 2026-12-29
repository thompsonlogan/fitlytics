import type { ProgramSummaryResponse } from "@/services/generated"

export type HistoryRangePreset = "all" | "30d" | "90d" | "block" | "custom"

export type HistoryRange = {
  preset: HistoryRangePreset
  from?: Date
  to?: Date
}

export const ALL_TIME: HistoryRange = { preset: "all" }

export function startOfDay(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate())
}

export function endOfDay(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate(), 23, 59, 59, 999)
}

// The last n calendar days, today included.
export function lastDays(n: 30 | 90, now = new Date()): HistoryRange {
  const from = new Date(now.getFullYear(), now.getMonth(), now.getDate() - (n - 1))
  return { preset: `${n}d`, from, to: endOfDay(now) }
}

export function customRange(from: Date, to: Date): HistoryRange {
  return { preset: "custom", from: startOfDay(from), to: endOfDay(to) }
}

// The dates of the training block today falls in, or null when no program
// covers today. When programs overlap, the most recently started one wins.
export function currentBlockRange(
  programs: ProgramSummaryResponse[] | undefined,
  now = new Date()
): HistoryRange | null {
  let current: { startDate: string; from: Date; to: Date } | null = null

  for (const { startDate, blocks } of programs ?? []) {
    if (!startDate || (current && startDate < current.startDate)) continue
    const start = new Date(startDate + "T00:00:00")
    const day = (offset: number) =>
      new Date(start.getFullYear(), start.getMonth(), start.getDate() + offset)

    for (const { weekStart, weekEnd } of blocks ?? []) {
      if (weekStart == null || weekEnd == null) continue
      const from = day((weekStart - 1) * 7)
      const to = endOfDay(day(weekEnd * 7 - 1))
      if (from <= now && now <= to) current = { startDate, from, to }
    }
  }

  return current && { preset: "block", from: current.from, to: current.to }
}

const PRESET_LABELS: Record<Exclude<HistoryRangePreset, "custom">, string> = {
  all: "All time",
  "30d": "Last 30 days",
  "90d": "Last 90 days",
  block: "This block",
}

const shortDate = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  year: "numeric",
})

export function rangeLabel({ preset, from, to }: HistoryRange): string {
  if (preset !== "custom") return PRESET_LABELS[preset]
  if (!from || !to) return "Custom"
  return shortDate.formatRange(from, to)
}
