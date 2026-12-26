import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { fireEvent, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

vi.mock(
  "lucide-react",
  async () => await vi.importActual<typeof import("lucide-react")>("lucide-react")
)

import { HistoryVideoDialog } from "@/components/history/history-video-dialog"
import { ServiceContext } from "@/services/context"
import type { ServiceApis } from "@/services/data"
import type { HistoryVideo } from "@/services/generated"

const CLIPS: HistoryVideo[] = [
  { id: "v1", setIndex: 0, reps: 5, loadKg: 100, rpe: 7, note: "Felt fast" },
  { id: "v2", setIndex: 2, reps: 3, loadKg: 110, rpe: 9 },
]

function setup(videos = CLIPS) {
  let calls = 0
  const list = vi.fn(async () => {
    calls++
    return CLIPS.map(({ id }) => ({ id, playbackUrl: `https://clips.test/${id}?sig=${calls}` }))
  })
  const onClose = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ServiceContext.Provider
        value={{
          apis: { videosApi: { apiSessionsSessionIdVideosGet: list } } as unknown as ServiceApis,
        }}
      >
        <HistoryVideoDialog
          entry={{ id: "e1", sessionId: "s1", exercise: "Squat", videos }}
          onClose={onClose}
        />
      </ServiceContext.Provider>
    </QueryClientProvider>
  )
  return { list, onClose, user: userEvent.setup() }
}

describe("HistoryVideoDialog", () => {
  it("switches between filmed sets, with each set's own numbers and note", async () => {
    const { list, user } = setup()
    expect(await screen.findByLabelText("Squat, Set 1 video")).toHaveAttribute(
      "src",
      "https://clips.test/v1?sig=1"
    )
    expect(list).toHaveBeenCalledWith({ sessionId: "s1" })
    expect(screen.getByText("220 lb")).toBeInTheDocument()
    expect(screen.getByText("Felt fast")).toBeInTheDocument()

    await user.click(screen.getByRole("button", { name: "Set 3" }))
    expect(screen.getByLabelText("Squat, Set 3 video")).toHaveAttribute(
      "src",
      "https://clips.test/v2?sig=1"
    )
    expect(screen.getByText("243 lb")).toBeInTheDocument()
    expect(screen.queryByText("Your note")).not.toBeInTheDocument()
  })

  it("has no set switcher for a single clip", async () => {
    setup(CLIPS.slice(0, 1))
    await screen.findByLabelText("Squat, Set 1 video")
    expect(screen.queryByRole("group", { name: "Filmed sets" })).not.toBeInTheDocument()
  })

  it("fetches a fresh link when playback fails and the user retries", async () => {
    const { user } = setup()
    fireEvent.error(await screen.findByLabelText("Squat, Set 1 video"))
    await user.click(screen.getByRole("button", { name: "Try again" }))
    await vi.waitFor(() =>
      expect(screen.getByLabelText("Squat, Set 1 video")).toHaveAttribute(
        "src",
        "https://clips.test/v1?sig=2"
      )
    )
  })

  it("closes from the close button", async () => {
    const { onClose, user } = setup()
    await user.click(await screen.findByRole("button", { name: "Close" }))
    expect(onClose).toHaveBeenCalled()
  })
})
