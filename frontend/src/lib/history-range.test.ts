import { describe, expect, it } from "vitest"

import { currentBlockRange, customRange, lastDays, rangeLabel } from "@/lib/history-range"

const program = {
  startDate: "2026-01-05",
  blocks: [
    { weekStart: 1, weekEnd: 4 },
    { weekStart: 5, weekEnd: 8 },
  ],
}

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
    const range = currentBlockRange([program], new Date(2026, 1, 10))
    expect(range?.from).toEqual(new Date(2026, 1, 2))
    expect(range?.to).toEqual(new Date(2026, 2, 1, 23, 59, 59, 999))
    expect(rangeLabel(range!)).toBe("This block")
  })

  it("skips finished programs, and prefers the latest start when two overlap", () => {
    const next = { startDate: "2026-02-23", blocks: [{ weekStart: 1, weekEnd: 4 }] }
    const undated = { blocks: [{ weekStart: 1, weekEnd: 52 }] }
    const from = (now: Date) => currentBlockRange([next, program, undated], now)?.from

    expect(from(new Date(2026, 2, 10))).toEqual(new Date(2026, 1, 23))
    expect(from(new Date(2026, 1, 25))).toEqual(new Date(2026, 1, 23))
    expect(from(new Date(2026, 1, 22))).toEqual(new Date(2026, 1, 2))
  })

  it("has no block range outside every program", () => {
    expect(currentBlockRange([program], new Date(2026, 5, 1))).toBeNull()
    expect(currentBlockRange([])).toBeNull()
    expect(currentBlockRange(undefined)).toBeNull()
  })
})
