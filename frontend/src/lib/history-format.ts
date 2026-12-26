import { kgToLbRounded } from "@/lib/units"

const dateFmt = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
})

export function formatLogDate(iso?: string): string {
  const d = iso ? new Date(iso) : null
  return !d || Number.isNaN(d.getTime()) ? "—" : dateFmt.format(d)
}

export function formatLoad(kg?: number): string {
  return kg == null ? "—" : `${kgToLbRounded(kg)} lb`
}

// "front_delts" → "Front delts"
export function muscleLabel(muscle: string): string {
  const words = muscle.replaceAll("_", " ")
  return words.charAt(0).toUpperCase() + words.slice(1)
}
