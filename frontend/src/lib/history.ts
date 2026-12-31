import { kgToLbRounded } from "@/lib/units"

export type HistoryRange = {
  preset: "all" | "30d" | "90d" | "block" | "custom"
  from?: Date
  to?: Date
}

export const ALL_TIME: HistoryRange = { preset: "all" }

export const logDateFormat = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
})

export function endOfDay(d: Date): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate(), 23, 59, 59, 999)
}

export function formatLogDate(iso?: string): string {
  const d = iso ? new Date(iso) : null
  return !d || Number.isNaN(d.getTime()) ? "—" : logDateFormat.format(d)
}

export function formatLoad(kg?: number): string {
  return kg == null ? "—" : `${kgToLbRounded(kg)} lb`
}
