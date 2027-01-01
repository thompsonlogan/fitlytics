import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { isResponseError, readApiProblem, videoProblem } from "@/services/api-error"
import { refreshHistory } from "@/hooks/use-history"
import { useServices } from "@/services/context"
import {
  type CreateVideoUploadResponse,
  type StoragePresignedUpload,
  type VideoResponse,
} from "@/services/generated"

// Pre-upload UX hints, sourced entirely from Vite build-time env (see
// frontend/.env). These only drive client-side validation messages and the
// dropzone caption — the server enforces the real limits regardless.
export const MAX_VIDEO_BYTES = Number(import.meta.env.VITE_MAX_VIDEO_BYTES)

export const ALLOWED_VIDEO_TYPES: readonly string[] =
  import.meta.env.VITE_ALLOWED_VIDEO_TYPES.split(",").flatMap((t) => {
    const trimmed = t.trim()
    return trimmed ? [trimmed] : []
  })

export function isAllowedVideoType(type: string, allowed?: string[]): boolean {
  return (allowed ?? (ALLOWED_VIDEO_TYPES as readonly string[])).includes(type)
}

// sessionVideosQueryKey scopes the per-session video list. Exported so callers
// can invalidate it after a mutation.
export const sessionVideosQueryKey = (sessionId: string) => ["session-videos", sessionId] as const

// useSessionVideos loads every video attached to the session's sets in one
// request. Returns [] until a session exists. Videos rarely change outside the
// user's own actions, so a generous stale window avoids refetch churn.
export function useSessionVideos(sessionId: string | undefined) {
  const { videosApi } = useServices()

  return useQuery({
    queryKey: sessionId ? sessionVideosQueryKey(sessionId) : ["session-videos", "disabled"],
    enabled: !!sessionId,
    queryFn: (): Promise<VideoResponse[]> =>
      videosApi.apiSessionsSessionIdVideosGet({ sessionId: sessionId! }),
    staleTime: 60 * 1000,
  })
}

const FORBIDDEN_UPLOAD_HEADERS = new Set(["content-length", "host"])

// putToStorage performs the direct browser→R2 upload via XHR (fetch can't
// report upload progress). It replays exactly the signed headers the backend
// returned, minus the ones browsers won't let scripts set.
function putToStorage(
  upload: StoragePresignedUpload,
  file: File,
  signal?: AbortSignal,
  onProgress?: (fraction: number) => void
): Promise<void> {
  return new Promise((resolve, reject) => {
    if (!upload.url) {
      reject(new Error("missing upload url"))
      return
    }
    const xhr = new XMLHttpRequest()
    xhr.open(upload.method || "PUT", upload.url, true)
    for (const [key, value] of Object.entries(upload.headers ?? {})) {
      if (FORBIDDEN_UPLOAD_HEADERS.has(key.toLowerCase())) continue
      xhr.setRequestHeader(key, value)
    }
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total)
    }
    const abort = () => xhr.abort()
    signal?.throwIfAborted()
    signal?.addEventListener("abort", abort, { once: true })
    xhr.onloadend = () => signal?.removeEventListener("abort", abort)
    xhr.timeout = 10 * 60 * 1000
    xhr.onabort = () => reject(new DOMException("Upload canceled", "AbortError"))
    xhr.ontimeout = () => reject(new Error("Upload timed out"))
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) resolve()
      else reject(new Error(`upload failed with status ${xhr.status}`))
    }
    xhr.onerror = () => reject(new Error("network error during upload"))
    xhr.send(file)
  })
}

// sessionId travels in the mutation vars (not a hook closure) so a video
// uploaded to a freshly-created session targets the right cache slot even
// before React has re-rendered with the new id.
export type UploadSetVideoVars = {
  sessionId: string
  setLogId: string
  file: File
  signal?: AbortSignal
  durationSec?: number
  note?: string
  onProgress?: (fraction: number) => void
}

async function retryUploadStep<T>(
  action: () => Promise<T>,
  signal?: AbortSignal,
  finalize = false
): Promise<T> {
  const busyDeadline = Date.now() + 125_000
  let failures = 0
  for (;;) {
    signal?.throwIfAborted()
    try {
      return await action()
    } catch (error) {
      signal?.throwIfAborted()
      let busy = false
      if (isResponseError(error)) {
        const problem = await readApiProblem(error)
        if (problem?.type === videoProblem.uploadsPaused) throw error
        busy =
          finalize && error.response.status === 409 && problem?.type === videoProblem.retryFinalize
        if (!busy && error.response.status < 500) throw error
      }
      if (busy ? Date.now() >= busyDeadline : ++failures >= 3) throw error
      await new Promise((resolve) => setTimeout(resolve, busy ? 4000 : finalize ? 2000 : 500))
    }
  }
}

export function useUploadSetVideo() {
  const { videosApi } = useServices()
  const queryClient = useQueryClient()

  return useMutation({
    retry: false,
    mutationFn: async (vars: UploadSetVideoVars): Promise<VideoResponse> => {
      const requestId = crypto.randomUUID()
      const reserve = (replacePendingId?: string) =>
        retryUploadStep(
          () =>
            videosApi.apiSessionsSessionIdSetLogsSetLogIdVideosPost({
              sessionId: vars.sessionId,
              setLogId: vars.setLogId,
              body: {
                requestId,
                replacePendingId,
                filename: vars.file.name,
                contentType: vars.file.type,
                sizeBytes: vars.file.size,
                durationSec: vars.durationSec,
                note: vars.note,
              },
            }),
          vars.signal
        )
      let created: CreateVideoUploadResponse
      try {
        created = await reserve()
      } catch (error) {
        vars.signal?.throwIfAborted()
        if (!isResponseError(error) || error.response.status !== 409) throw error
        const pendingId = error.response.headers.get("X-Pending-Upload-ID")
        if (
          !pendingId ||
          !window.confirm(
            "An unfinished upload may still be running on another device. Cancel it and use another daily attempt for this video?"
          )
        )
          throw error
        created = await reserve(pendingId)
      }
      const videoId = created.video?.id
      if (!created.upload || !videoId) throw new Error("upload was not reserved")
      try {
        // A lost PUT response can still mean the bytes arrived. Only retry verification.
        await putToStorage(created.upload, vars.file, vars.signal, vars.onProgress).catch(() => {
          vars.signal?.throwIfAborted()
        })
        return await retryUploadStep(
          () => videosApi.apiVideosVideoIdFinalizePost({ videoId }, { signal: vars.signal }),
          vars.signal,
          true
        )
      } catch (error) {
        if (!vars.signal?.aborted) throw error
        try {
          await videosApi.apiVideoUploadsAttemptIdDelete({ attemptId: videoId })
        } catch (cancelError) {
          if (isResponseError(cancelError) && cancelError.response.status === 409) {
            return videosApi.apiVideosVideoIdFinalizePost({ videoId })
          }
        }
        throw error
      }
    },
    onSuccess: (_data, vars) => {
      queryClient.invalidateQueries({ queryKey: sessionVideosQueryKey(vars.sessionId) })
      refreshHistory(queryClient)
    },
  })
}

export type DeleteSetVideoVars = { sessionId: string; videoId: string }

export function useDeleteSetVideo() {
  const { videosApi } = useServices()
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (vars: DeleteSetVideoVars): Promise<void> => {
      await videosApi.apiVideosVideoIdDelete({ videoId: vars.videoId })
    },
    onSuccess: (_data, vars) => {
      queryClient.invalidateQueries({ queryKey: sessionVideosQueryKey(vars.sessionId) })
      refreshHistory(queryClient)
    },
  })
}

export type UpdateVideoNoteVars = { sessionId: string; videoId: string; note: string }

export function useUpdateVideoNote() {
  const { videosApi } = useServices()
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: (vars: UpdateVideoNoteVars): Promise<VideoResponse> =>
      videosApi.apiVideosVideoIdPatch({ videoId: vars.videoId, body: { note: vars.note } }),
    onSuccess: (_data, vars) => {
      queryClient.invalidateQueries({ queryKey: sessionVideosQueryKey(vars.sessionId) })
      refreshHistory(queryClient)
    },
  })
}
