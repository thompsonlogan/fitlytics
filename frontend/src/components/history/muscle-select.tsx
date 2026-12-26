import { OptionMenu } from "@/components/history/option-menu"
import { muscleLabel } from "@/lib/history-format"

type MuscleSelectProps = {
  muscles: string[]
  value: string | null
  onChange: (muscle: string | null) => void
  className?: string
}

export function MuscleSelect({ muscles, value, onChange, className }: MuscleSelectProps) {
  return (
    <OptionMenu
      label="Muscle"
      value={value ?? ""}
      options={[
        { value: "", label: "All muscles" },
        ...muscles.map((m) => ({ value: m, label: muscleLabel(m) })),
      ]}
      onChange={(m) => onChange(m || null)}
      className={className}
    />
  )
}
