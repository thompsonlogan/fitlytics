import { Search } from "lucide-react"

import { Input } from "@/components/ui/input"
import { cn } from "@/lib/utils"

type HistorySearchProps = {
  value: string
  onChange: (text: string) => void
  className?: string
}

export function HistorySearch({ value, onChange, className }: HistorySearchProps) {
  return (
    <div className={cn("relative", className)}>
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
      <Input
        type="search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="Search exercises…"
        aria-label="Search exercises"
        className="h-full pl-8"
      />
    </div>
  )
}
