import { afterEach, describe, expect, it, vi } from "vitest"
import { renderHook } from "@testing-library/react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"

import { isAllowedVideoType, sessionVideosQueryKey, useUploadSetVideo } from "./use-set-videos"
import { ResponseError } from "@/services/generated/runtime"
import { ServiceContext } from "@/services/context"
import type { ServiceApis } from "@/services/data"
import type { VideosApi } from "@/services/generated"

describe("use-set-videos client guards", () => {
  it("rejects non-video / unsupported types", () => {
    expect(isAllowedVideoType("image/gif")).toBe(false)
    expect(isAllowedVideoType("application/pdf")).toBe(false)
    expect(isAllowedVideoType("video/avi")).toBe(false)
    expect(isAllowedVideoType("")).toBe(false)
  })

  it("isAllowedVideoType uses the provided allowed list when given", () => {
    const custom = ["video/avi", "video/mkv"]
    expect(isAllowedVideoType("video/avi", custom)).toBe(true)
    expect(isAllowedVideoType("video/mp4", custom)).toBe(false)
  })
})

function setup() {
  const client = new QueryClient()
  const key = sessionVideosQueryKey("s1")
  client.setQueryData(key, [{ id: "original" }])
  const reserve = vi.fn().mockResolvedValue({
    video: { id: "new" },
    upload: {
      url: "https://storage.test/staging/key",
      headers: { "If-None-Match": "*", "Content-Type": "video/mp4", "Content-Length": "1" },
    },
  })
  const finalize = vi.fn().mockResolvedValue({ id: "new", status: "ready" })
  const cancel = vi.fn().mockResolvedValue(undefined)
  const api: Partial<VideosApi> = {
    apiSessionsSessionIdSetLogsSetLogIdVideosPost: reserve,
    apiVideosVideoIdFinalizePost: finalize,
    apiVideoUploadsAttemptIdDelete: cancel,
  }
  const services = { apis: { videosApi: api } as unknown as ServiceApis }
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <ServiceContext.Provider value={services}>{children}</ServiceContext.Provider>
    </QueryClientProvider>
  )
  const { result } = renderHook(() => useUploadSetVideo(), { wrapper })
  const controller = new AbortController()
  const send = vi.fn()
  const header = vi.fn()
  vi.stubGlobal(
    "XMLHttpRequest",
    class {
      upload = {}
      status = 200
      open = vi.fn()
      setRequestHeader = header
      onload = vi.fn()
      onerror = vi.fn()
      onabort = vi.fn()
      abort() {
        this.onabort()
      }
      send() {
        if (send() === "lost") this.onerror()
        else this.onload()
      }
    }
  )
  const run = () =>
    result.current.mutateAsync({
      sessionId: "s1",
      setLogId: "l1",
      file: new File(["x"], "a.mp4", { type: "video/mp4" }),
      signal: controller.signal,
    })
  return { client, key, reserve, finalize, cancel, send, header, run, controller }
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe("useUploadSetVideo", () => {
  it("waits for a busy verifier without canceling or resending bytes", async () => {
    vi.useFakeTimers()
    const { finalize, send, cancel, run } = setup()
    for (let i = 0; i < 4; i++) {
      finalize.mockRejectedValueOnce(
        new ResponseError(Response.json({ type: "urn:fitlytics:retry-finalize" }, { status: 409 }))
      )
    }
    const result = run()
    await vi.advanceTimersByTimeAsync(17000)
    await expect(result).resolves.toMatchObject({ id: "new" })
    expect(send).toHaveBeenCalledTimes(1)
    expect(cancel).not.toHaveBeenCalled()
  })

  it("does not cancel when the final response is uncertain", async () => {
    vi.useFakeTimers()
    const { finalize, cancel, run } = setup()
    finalize.mockRejectedValue(new Error("offline"))
    const failed = expect(run()).rejects.toThrow("offline")
    await vi.advanceTimersByTimeAsync(5000)
    await failed
    expect(cancel).not.toHaveBeenCalled()
  })

  it.each([true, false])(
    "requires confirmation to replace the identified pending transfer (%s)",
    async (confirmed) => {
      vi.stubGlobal(
        "confirm",
        vi.fn(() => confirmed)
      )
      const { reserve, run, send } = setup()
      reserve.mockRejectedValueOnce(
        new ResponseError(
          new Response(null, { status: 409, headers: { "X-Pending-Upload-ID": "previous" } })
        )
      )
      if (confirmed) {
        await run()
        expect(reserve.mock.calls[1][0].body).toEqual({
          ...reserve.mock.calls[0][0].body,
          replacePendingId: "previous",
        })
      } else {
        await expect(run()).rejects.toBeInstanceOf(ResponseError)
        expect(reserve).toHaveBeenCalledTimes(1)
        expect(send).not.toHaveBeenCalled()
      }
    }
  )

  it("reuses the request ID and finalizes a lost PUT and lost API response without resending bytes", async () => {
    vi.useFakeTimers()
    const { reserve, send, finalize, header, run, client, key } = setup()
    reserve.mockRejectedValueOnce(new Error("network"))
    send.mockReturnValueOnce("lost")
    finalize.mockRejectedValueOnce(new Error("network"))
    const promise = run()
    await vi.advanceTimersByTimeAsync(3000)
    await expect(promise).resolves.toMatchObject({ id: "new" })
    expect(reserve).toHaveBeenCalledTimes(2)
    expect(reserve.mock.calls[0][0].body.requestId).toBeTruthy()
    expect(reserve.mock.calls[0][0]).toEqual(reserve.mock.calls[1][0])
    expect(send).toHaveBeenCalledTimes(1)
    expect(header).toHaveBeenCalledWith("If-None-Match", "*")
    expect(header).not.toHaveBeenCalledWith("Content-Length", "1")
    expect(finalize.mock.calls.map((call) => call[0])).toEqual([
      { videoId: "new" },
      { videoId: "new" },
    ])
    expect(client.getQueryState(key)?.isInvalidated).toBe(true)
  })
  it("cancels an aborted transfer and keeps the original clip", async () => {
    const { controller, send, run, cancel, finalize, client, key } = setup()
    send.mockImplementation(() => controller.abort())
    await expect(run()).rejects.toMatchObject({ name: "AbortError" })
    expect(cancel).toHaveBeenCalledWith({ attemptId: "new" })
    expect(finalize).not.toHaveBeenCalled()
    expect(client.getQueryData(key)).toEqual([{ id: "original" }])
    expect(client.getQueryState(key)?.isInvalidated).toBe(false)
  })
  it("does not retry a quota denial", async () => {
    const { reserve, run, send } = setup()
    reserve.mockRejectedValue(new ResponseError(new Response(null, { status: 429 })))
    await expect(run()).rejects.toBeInstanceOf(ResponseError)
    expect(reserve).toHaveBeenCalledTimes(1)
    expect(send).not.toHaveBeenCalled()
  })
  it("recovers a publication that won a cancellation race", async () => {
    const { controller, send, run, cancel } = setup()
    send.mockImplementation(() => controller.abort())
    cancel.mockRejectedValue(new ResponseError(new Response(null, { status: 409 })))
    await expect(run()).resolves.toMatchObject({ id: "new" })
  })
})
