import { blockForWeek, computeTodayPosition, type Program } from "@/lib/program-data"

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

// The dates of the training block today falls in, or null when today is
// outside the program (or the program has no start date).
export function currentBlockRange(
  program: Pick<Program, "startDate" | "weeks" | "blocks"> | null | undefined,
  now = new Date()
): HistoryRange | null {
  if (!program?.startDate) return null
  const pos = computeTodayPosition(program.startDate, program.weeks.length, now)
  const block = pos && blockForWeek(program.blocks, pos.week)
  if (!block) return null

  const start = new Date(program.startDate + "T00:00:00")
  const day = (offset: number) =>
    new Date(start.getFullYear(), start.getMonth(), start.getDate() + offset)
  return {
    preset: "block",
    from: day((block.weekStart - 1) * 7),
    to: endOfDay(day(block.weekEnd * 7 - 1)),
  }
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
