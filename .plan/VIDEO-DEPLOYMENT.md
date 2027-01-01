# Video deployment plan

## Plan 033 · Transactional uploads

One upload per athlete can be in progress. A replacement keeps the original
playable until publication. It fits at the slot limit and consumes a daily
attempt even on cancellation or failure. Retrying with the same `request_id`
keeps the original 10-minute PUT deadline. Finalization has 15 additional
minutes. Use the reservation's video ID to retry finalize or cancel with
`DELETE /api/video-uploads/{attemptId}`.

1. Stop old reservations on **all** API instances, drain grants and in-flight
   transfers, then stop old writers. Check remaining pending clips before V4.
   The migration preserves ready clips and recent quota history. It soft-deletes
   unfinished legacy rows and marks their objects `inspect` for manual review.
2. Apply Flyway V4, deploy the API with `VIDEO_UPLOADS_ENABLED=false`, then
   rebuild the SPA. Keep `VITE_MAX_VIDEO_BYTES` aligned with `MAX_VIDEO_BYTES`.
   The switch leaves finalization, playback and deletion available.
3. Keep R2 private. Allow PUT and GET from the app origin with `Content-Type`
   and `If-None-Match`. The browser sets Content-Length. The API needs
   read, write, copy and delete access to the bucket.
4. From `backend/`, using an isolated private test bucket, run `go test -count=1 -v ./internal/storage -run TestPrivateR2Upload`
   with test-only `TEST_R2_ENDPOINT`, `TEST_R2_BUCKET`, `TEST_R2_ACCESS_KEY_ID`
   and `TEST_R2_SECRET_ACCESS_KEY`. Confirm it ran. Enable only in staging
   for browser tests. Check CORS, expiry, interrupted replacements, cancellation,
   and replay after a lost response on desktop and mobile. Verify that only
   permanent keys play and that prior coach notes stay on the old video.
5. Enable grants only after these checks pass. Monitor `video_delete_jobs`.
   Retired published keys get an immediate deletion attempt. Staging and
   uncertain copies stay queued past the write window. The background worker
   follows in plan 034, so keep traffic limited until it runs.

To roll back, pause grants and retain the V4 schema, finalizer and cleanup
records. Do not restart the old upload path over active reservations.
