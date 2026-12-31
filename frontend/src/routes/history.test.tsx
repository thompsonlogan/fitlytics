import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

vi.mock(
  "lucide-react",
  async () => await vi.importActual<typeof import("lucide-react")>("lucide-react")
)

import { HISTORY_QUERY_KEY } from "@/hooks/use-history"
import { HistoryPage } from "@/routes/history"
import { MOBILE_MAX_WIDTH } from "@/lib/breakpoints"
import { ServiceContext } from "@/services/context"
import type { ServiceApis } from "@/services/data"
import { setViewportWidth } from "@/test/mocks/match-media-mock"
import type {
  ApiHistoryGetRequest,
  HistoryEntry,
  HistoryPage as Page,
  ProgramSummaryResponse,
} from "@/services/generated"

const ENTRY: HistoryEntry = {
  id: "e1",
  sessionId: "s1",
  date: "2026-09-04T12:00:00Z",
  exercise: "Comp Squat",
  sets: 3,
  reps: 2,
  topLoadKg: 151.95,
  topRpe: 9,
  videos: [],
}

const daysFromToday = (days: number) => {
  const now = new Date()
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + days)
}
const endOf = (day: Date) => new Date(day.getFullYear(), day.getMonth(), day.getDate(), 23, 59, 59, 999)

function setup(page: Partial<Page> = {}, programs: ProgramSummaryResponse[] = []) {
  const get = vi.fn(async (req: ApiHistoryGetRequest, _init?: RequestInit): Promise<Page> => ({
    entries: [ENTRY],
    total: 40,
    limit: req.limit,
    offset: req.offset,
    ...page,
  }))
  const apis = {
    historyApi: { apiHistoryGet: get },
    referenceApi: {
      apiReferenceMusclesGet: vi.fn(async () => ({
        muscles: [{ value: "front_delts", displayName: "Front delts" }],
      })),
    },
    programsApi: { apiProgramsGet: vi.fn(async () => programs) },
  } as unknown as ServiceApis

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <ServiceContext.Provider value={{ apis }}>
        <HistoryPage />
      </ServiceContext.Provider>
    </QueryClientProvider>
  )
  return { client, get, lastRequest: () => get.mock.lastCall![0], user: userEvent.setup() }
}

describe("HistoryPage", () => {
  it("lists the log newest first, in lb", async () => {
    const { lastRequest } = setup()
    const row = (await screen.findByText("Comp Squat")).closest("tr")!
    expect(within(row).getByText("335 lb")).toBeInTheDocument()
    expect(lastRequest()).toMatchObject({ orderBy: "date", order: "desc", limit: 15, offset: 0 })
  })

  it("pages through the server and stops at the ends", async () => {
    const { lastRequest, user } = setup()
    expect(await screen.findByText("1–15 of 40")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Previous page" })).toBeDisabled()

    await user.click(screen.getByRole("button", { name: "Next page" }))
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(await screen.findByText("31–40 of 40")).toBeInTheDocument()
    expect(lastRequest().offset).toBe(30)
    expect(screen.getByRole("button", { name: "Next page" })).toBeDisabled()
  })

  it("returns to page 1 when a filter, the sort or the page size changes", async () => {
    const { lastRequest, user } = setup()
    const nextPage = async () => {
      await user.click(await screen.findByRole("button", { name: "Next page" }))
      await waitFor(() => expect(lastRequest().offset).toBeGreaterThan(0))
    }

    await nextPage()
    await user.click(await screen.findByRole("menuitem", { name: /Front delts/ }))
    await waitFor(() => expect(lastRequest()).toMatchObject({ muscle: "front_delts", offset: 0 }))

    await nextPage()
    await user.click(screen.getByRole("button", { name: "Filmed only" }))
    await waitFor(() => expect(lastRequest()).toMatchObject({ filmed: true, offset: 0 }))

    await nextPage()
    await user.click(screen.getByRole("menuitem", { name: /Weight/ }))
    await waitFor(() =>
      expect(lastRequest()).toMatchObject({ orderBy: "weight", order: "desc", offset: 0 })
    )

    await nextPage()
    await user.click(screen.getByRole("menuitem", { name: "50" }))
    await waitFor(() => expect(lastRequest()).toMatchObject({ limit: 50, offset: 0 }))
  })

  it("can't page past a filter that is still loading, and cancels it when superseded", async () => {
    const { get, lastRequest, user } = setup()
    const next = await screen.findByRole("button", { name: "Next page" })

    let resolve!: (page: Page) => void
    get.mockImplementationOnce(() => new Promise((r) => (resolve = r)))
    await user.click(screen.getByRole("button", { name: "Filmed only" }))
    expect(next).toBeDisabled()
    await user.click(next)
    expect(lastRequest()).toMatchObject({ filmed: true, offset: 0 })

    resolve({ entries: [ENTRY], total: 1 })
    expect(await screen.findByText("1–1 of 1")).toBeInTheDocument()
    expect(screen.getByText("Comp Squat")).toBeInTheDocument()

    get.mockImplementationOnce(() => new Promise(() => {}))
    await user.click(screen.getByRole("menuitem", { name: /Weight/ }))
    const signal = get.mock.lastCall![1]!.signal!
    expect(signal.aborted).toBe(false)
    await user.click(screen.getByRole("button", { name: "Filmed only" }))
    expect(signal.aborted).toBe(true)
  })

  it("can't page past a cached filter until its refresh lands", async () => {
    const { get, lastRequest, user } = setup()
    const next = await screen.findByRole("button", { name: "Next page" })
    const filmed = screen.getByRole("button", { name: "Filmed only" })
    await user.click(filmed)
    await waitFor(() => expect(next).toBeEnabled())

    let resolve!: (page: Page) => void
    get.mockImplementationOnce(() => new Promise((r) => (resolve = r)))
    await user.click(filmed)
    expect(screen.getByText("1–15 of 40")).toBeInTheDocument()
    expect(next).toBeDisabled()
    await user.click(next)

    resolve({ entries: [ENTRY], total: 1 })
    expect(await screen.findByText("1–1 of 1")).toBeInTheDocument()
    expect(screen.getByText("Comp Squat")).toBeInTheDocument()
    expect(lastRequest().offset).toBe(0)
  })

  it("falls back to the last page when the log shrinks below the current one", async () => {
    const { client, get, lastRequest, user } = setup()
    const next = await screen.findByRole("button", { name: "Next page" })
    await user.click(next)
    await waitFor(() => expect(next).toBeEnabled())
    await user.click(next)
    expect(await screen.findByText("31–40 of 40")).toBeInTheDocument()

    get.mockImplementation(async ({ offset = 0 }) => ({
      entries: offset < 20 ? [ENTRY] : [],
      total: 20,
    }))
    await client.invalidateQueries({ queryKey: HISTORY_QUERY_KEY })
    expect(await screen.findByText("16–20 of 20")).toBeInTheDocument()
    expect(await screen.findByText("Comp Squat")).toBeInTheDocument()
    expect(lastRequest().offset).toBe(15)
  })

  it("debounces search into one trimmed request", async () => {
    const { get, lastRequest, user } = setup()
    await screen.findByText("Comp Squat")
    await user.type(screen.getByLabelText("Search exercises"), "squat ")
    await waitFor(() => expect(lastRequest().search).toBe("squat"))
    expect(get).toHaveBeenCalledTimes(2)
  })

  it("filters by whole days, for a preset or a picked day", async () => {
    const { lastRequest, user } = setup()
    await user.click(await screen.findByRole("button", { name: "Date range: All time" }))
    expect(screen.queryByRole("button", { name: "This block" })).not.toBeInTheDocument()
    await user.click(await screen.findByRole("button", { name: "Last 30 days" }))
    await waitFor(() =>
      expect(lastRequest()).toMatchObject({ from: daysFromToday(-29), to: endOf(daysFromToday(0)) })
    )

    await user.click(screen.getByRole("button", { name: "Date range: Last 30 days" }))
    await user.click(await screen.findByRole("button", { name: /^Today/ }))
    await user.click(await screen.findByRole("button", { name: /^Today/ }))
    await waitFor(() =>
      expect(lastRequest()).toMatchObject({ from: daysFromToday(0), to: endOf(daysFromToday(0)) })
    )
  })

  it("offers the current block of the most recently started program", async () => {
    const program = (startsIn: number): ProgramSummaryResponse => ({
      startDate: daysFromToday(startsIn).toLocaleDateString("en-CA"),
      blocks: [
        { weekStart: 1, weekEnd: 2 },
        { weekStart: 3, weekEnd: 4 },
      ],
    })
    const { lastRequest, user } = setup({}, [program(-20), program(-15), program(-27), program(1)])
    await user.click(await screen.findByRole("button", { name: "Date range: All time" }))
    await user.click(await screen.findByRole("button", { name: "This block" }))
    await waitFor(() =>
      expect(lastRequest()).toMatchObject({ from: daysFromToday(-1), to: endOf(daysFromToday(12)) })
    )
  })

  it("separates an empty log from filters that match nothing", async () => {
    const { user } = setup({ entries: [], total: 0 })
    expect(await screen.findByText("No logged lifts yet")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Filmed only" }))
    expect(await screen.findByText("No lifts match")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Clear filters" }))
    expect(await screen.findByText("No logged lifts yet")).toBeInTheDocument()
  })

  it("on a phone, shows cards and filters from a sheet", async () => {
    setViewportWidth(MOBILE_MAX_WIDTH)
    const { lastRequest, user } = setup()
    expect((await screen.findByText("Comp Squat")).closest("li")).toBeInTheDocument()
    expect(screen.queryByRole("table")).not.toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Filters" }))
    await user.click(await screen.findByRole("button", { name: "Filmed only" }))
    await waitFor(() => expect(lastRequest().filmed).toBe(true))

    await user.click(await screen.findByRole("button", { name: "Show 40 lifts" }))
    await waitFor(() => expect(screen.queryByText("Filter and sort")).not.toBeInTheDocument())
    expect(screen.getByRole("button", { name: "Filters, 1 active" })).toBeInTheDocument()
  })
})
