import { OptionMenu } from "@/components/history/option-menu"
import type { Muscle } from "@/services/generated"

type MuscleSelectProps = {
  muscles: Muscle[]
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
        ...muscles.map((m) => ({ value: m.value ?? "", label: m.displayName ?? "" })),
      ]}
      onChange={(m) => onChange(m || null)}
      className={className}
    />
  )
}
