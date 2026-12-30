import { OptionMenu } from "@/components/history/option-menu"

type MuscleSelectProps = {
  muscles: string[]
  value: string | null
  onChange: (muscle: string | null) => void
  className?: string
}

// "front_delts" → "Front delts"
function muscleLabel(muscle: string): string {
  const words = muscle.replaceAll("_", " ")
  return words.charAt(0).toUpperCase() + words.slice(1)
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
