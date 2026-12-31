import { Video } from "lucide-react"

import { Toggle } from "@/components/ui/toggle"
import { cn } from "@/lib/utils"

type FilmedToggleProps = {
  value: boolean
  onChange: (filmed: boolean) => void
  className?: string
}

export function FilmedToggle({ value, onChange, className }: FilmedToggleProps) {
  return (
    <Toggle
      variant="outline"
      pressed={value}
      onPressedChange={onChange}
      className={cn("font-normal aria-pressed:border-foreground/40", className)}
    >
      <Video className="size-3.5" />
      Filmed only
    </Toggle>
  )
}
