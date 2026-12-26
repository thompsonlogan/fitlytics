import { describe, expect, it } from "vitest"

import { currentBlockRange, customRange, lastDays, rangeLabel } from "@/lib/history-range"
import type { Program } from "@/lib/program-data"

const program = {
  startDate: "2026-01-05",
  weeks: Array.from({ length: 8 }, (_, i) => ({ id: `w${i}`, sequence: i + 1, days: [] })),
  blocks: [
    { id: "a", sequence: 1, name: null, weekStart: 1, weekEnd: 4 },
    { id: "b", sequence: 2, name: null, weekStart: 5, weekEnd: 8 },
  ],
} satisfies Pick<Program, "startDate" | "weeks" | "blocks">

describe("history ranges", () => {
  it("covers whole days, today included", () => {
    const { from, to } = lastDays(30, new Date(2026, 2, 30, 15))
    expect(from).toEqual(new Date(2026, 2, 1))
    expect(to).toEqual(new Date(2026, 2, 30, 23, 59, 59, 999))
  })

  it("extends a custom range to the end of its last day", () => {
    const day = new Date(2026, 1, 1, 9)
    expect(customRange(day, day)).toMatchObject({
      from: new Date(2026, 1, 1),
      to: new Date(2026, 1, 1, 23, 59, 59, 999),
    })
  })

  it("resolves the block today falls in", () => {
    const range = currentBlockRange(program, new Date(2026, 1, 10))
    expect(range?.from).toEqual(new Date(2026, 1, 2))
    expect(range?.to).toEqual(new Date(2026, 2, 1, 23, 59, 59, 999))
    expect(rangeLabel(range!)).toBe("This block")
  })

  it("has no block range outside the program", () => {
    expect(currentBlockRange(program, new Date(2026, 5, 1))).toBeNull()
    expect(currentBlockRange(null)).toBeNull()
  })
})
