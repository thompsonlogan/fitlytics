import { Check, ChevronDown } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { cn } from "@/lib/utils"

type OptionMenuProps<T extends string | number> = {
  label: string
  value: T
  options: { value: T; label: string }[]
  onChange: (value: T) => void
  className?: string
}

export function OptionMenu<T extends string | number>({
  label,
  value,
  options,
  onChange,
  className,
}: OptionMenuProps<T>) {
  const current = options.find((o) => o.value === value)?.label ?? String(value)

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`${label}: ${current}`}
        render={
          <Button
            variant="outline"
            className={cn("justify-between gap-1.5 font-normal", className)}
          />
        }
      >
        <span className="truncate">{current}</span>
        <ChevronDown className="size-3.5 text-muted-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="max-h-80 w-auto min-w-(--anchor-width)">
        {options.map((o) => (
          <DropdownMenuItem key={o.value} onClick={() => onChange(o.value)}>
            <Check className={cn("size-3.5", o.value === value ? "opacity-100" : "opacity-0")} />
            {o.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
