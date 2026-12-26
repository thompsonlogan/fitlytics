import { cn } from "@/lib/utils"

const HARD_RPE = 9

export function RpeValue({ value }: { value: number | undefined }) {
  if (value == null) return "—"
  return (
    <span
      className={cn(value >= HARD_RPE && "font-semibold text-amber-600 dark:text-amber-400")}
    >
      {value}
    </span>
  )
}
