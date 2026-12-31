import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

vi.mock(
  "lucide-react",
  async () => await vi.importActual<typeof import("lucide-react")>("lucide-react")
)

import { VideoDropZone } from "@/components/workout/video-drop-zone"

vi.mock("@/hooks/use-set-videos", () => ({
  MAX_VIDEO_BYTES: 75 * 1024 * 1024,
  ALLOWED_VIDEO_TYPES: ["video/mp4", "video/quicktime", "video/webm"],
}))

function renderZone(isMobile: boolean) {
  const onBrowse = vi.fn()
  const onRecord = vi.fn()
  const view = render(
    <VideoDropZone
      isMobile={isMobile}
      setNumber={2}
      onBrowse={onBrowse}
      onRecord={onRecord}
      dragOver={false}
      setDragOver={vi.fn()}
      onDrop={vi.fn()}
    />
  )
  return { onBrowse, onRecord, ...view }
}

describe("VideoDropZone", () => {
  it.each([true, false])("shows the configured limit on mobile=%s", (isMobile) => {
    renderZone(isMobile)
    expect(screen.getByText(/MP4, MOV, WEBM .* up to 75\.0 MiB/)).toBeInTheDocument()
  })

  it("browses files when the desktop zone is clicked", async () => {
    const user = userEvent.setup()
    const { onBrowse } = renderZone(false)

    await user.click(screen.getByRole("button"))

    expect(onBrowse).toHaveBeenCalled()
  })

  it("routes Record to the camera and Library to the file picker", async () => {
    const user = userEvent.setup()
    const { onBrowse, onRecord } = renderZone(true)

    await user.click(screen.getByRole("button", { name: "Record" }))
    expect(onRecord).toHaveBeenCalledTimes(1)
    expect(onBrowse).not.toHaveBeenCalled()

    await user.click(screen.getByRole("button", { name: "Library" }))
    expect(onBrowse).toHaveBeenCalledTimes(1)
  })
})
