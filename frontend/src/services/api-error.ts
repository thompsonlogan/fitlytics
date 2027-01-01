import { ResponseError } from "./generated/runtime"

export const videoProblem = {
  uploadsPaused: "urn:fitlytics:uploads-paused",
  retryFinalize: "urn:fitlytics:retry-finalize",
  slotsFull: "urn:fitlytics:video-slots",
  dailyLimit: "urn:fitlytics:video-daily-limit",
} as const

export function isResponseError(err: unknown): err is ResponseError {
  return err instanceof ResponseError
}

export function isResponseErrorWithStatus(err: unknown, status: number): err is ResponseError {
  return isResponseError(err) && err.response.status === status
}

export function isFieldValidationError(err: unknown): err is ResponseError {
  return (
    isResponseError(err) &&
    err.response.status >= 400 &&
    err.response.status < 500 &&
    err.response.status !== 401 &&
    err.response.status !== 403
  )
}

export async function readApiProblem(err: unknown) {
  if (!isResponseError(err)) return undefined
  try {
    const body: unknown = await err.response.clone().json()
    if (!body || typeof body !== "object") return undefined
    const type = "type" in body && typeof body.type === "string" ? body.type : undefined
    const detail = "detail" in body && typeof body.detail === "string" ? body.detail : undefined
    const legacy = "error" in body && typeof body.error === "string" ? body.error : undefined
    return { type, detail: detail || legacy }
  } catch {
    return undefined
  }
}

export async function readApiErrorMessage(err: unknown): Promise<string | undefined> {
  return (await readApiProblem(err))?.detail
}
