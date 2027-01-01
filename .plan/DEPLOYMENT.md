# Fitlytics deployment plan

Use this checklist for the combined Coolify release. It covers changes through
plan 034. Update it in each subsequent PR with the actual configuration,
migrations, deployment order, verification and rollback steps. Keep one
current checklist even after individual implementation plans are retired.

## Before release

- [ ] Record the release commit, current frontend and API images, nonsecret
      settings and applied Flyway version. Verify a recent [database backup](../database/BACKUPS.md).
- [ ] Rehearse the upgrade in staging with a separate database and private R2
      bucket. Check existing clip sizes, owners above quota and pending uploads
      before reducing limits. Keep the current byte limit on both apps if needed.
- [ ] Confirm both Coolify apps use the intended release. Coordinate automatic
      deployments so no old writer runs against the upgraded database.

## Coolify settings

| Application | Phase | Variable | Release value |
| --- | --- | --- | --- |
| Backend | Runtime | `VIDEO_UPLOADS_ENABLED` | New, default `false`. Keep off during cutover. |
| Backend | Runtime | `VIDEO_CLEANUP_ENABLED` | New, default `false`. Enable reporting first. |
| Backend | Runtime | `VIDEO_CLEANUP_DRY_RUN` | New, default `true`. |
| Backend | Runtime | `VIDEO_CLEANUP_INTERVAL` | New, default `1m`. |
| Backend | Runtime | `VIDEO_CLEANUP_CONCURRENCY` | New, default `2`. |
| Backend | Runtime | `VIDEO_CLEANUP_APPROVED_RUN` | New, unset until a clean inventory is reviewed. |
| Backend | Runtime | `MAX_VIDEO_BYTES` | `104857600` |
| Backend | Runtime | `MAX_VIDEOS_PER_USER` | `5` |
| Backend | Runtime | `MAX_VIDEOS_PER_DAY` | `10` |
| Frontend | Build | `VITE_MAX_VIDEO_BYTES` | Match the backend byte limit. |
| Frontend | Build | `VITE_ALLOWED_VIDEO_TYPES` | `video/mp4,video/quicktime,video/webm` |

Verify existing overrides. No variables are removed. Preserve the backend
database, WorkOS and R2 settings, production app origin and frontend
`BACKEND_UPSTREAM`. Keep auth bypass unset. No Stripe changes through 034.

## Cutover order

1. Before V4, block new reservations on every old API instance. The old API
   ignores the new switch. Let outstanding PUT grants expire (10 minutes),
   drain in-flight transfers and finalizations, inspect pending clips, then
   stop the old writers. If already on V4, stop those writers before V5 too.
2. Run [production Flyway](../database/docker-compose.prod.yml) once with
   versioned migrations only. Verify V4 preserves ready clips, imports the
   last 24 hours of attempts and soft-deletes unfinished legacy rows. Review
   legacy objects marked `inspect` before considering any removal. Verify V5 installs both deletion triggers and inventory tables.
3. Deploy the backend with grants off. Verify health, login, workout logging,
   playback and deletion with test accounts. Rebuild and deploy the frontend.
4. Keep R2 private. Verify app-origin CORS for PUT and GET with
   `Content-Type` and `If-None-Match`. The browser sets Content-Length.
   Confirm the API can list, read, copy, write and delete within its bucket.
5. Verify that only temporary uploads use `staging/`. Configure an R2
   [lifecycle rule](https://developers.cloudflare.com/r2/buckets/object-lifecycles/)
   to expire objects after one day with the exact prefix `staging/`. Test in
   staging first. Never apply it to the entire bucket, `videos/` or legacy
   `users/` keys. Expiration is asynchronous and leaves database jobs intact.

6. Enable cleanup in dry run. Follow the [worker checklist](../backend/README.md#video-cleanup-flyway-v5).
   Review a complete inventory, test deletion and restart on disposable staging
   data, then approve a separate clean production run before disabling dry run.
   Deletion and replacement queue objects even while the worker is off.

## Upload checks before enabling production

Enable grants in staging only. Use synthetic clips and keep signed URLs out
of logs and tickets.

- [ ] On desktop and mobile, confirm the correct file types and size hints,
      successful upload, seeking and playback for the athlete and linked coach.
- [ ] With separate test reservations, verify R2 rejects wrong lengths,
      changed MIME types, missing create-only headers, repeated PUTs to an
      existing key and expired grants. Verify a mismatched source ETag blocks
      copying. Only the permanent copy should be playable.
- [ ] Cancel or interrupt a replacement. Confirm the original and coach notes
      survive. Retry a lost finalize response by ID and verify one publication.
      The new clip should be unreviewed.
- [ ] Verify one unfinished upload per owner, replacement at capacity and the
      rolling daily limit. Deletion and cancellation do not refund attempts.
      Reload during a transfer and confirm a new upload offers to cancel only
      the unfinished attempt. Declining should leave the other transfer intact.
- [ ] Monitor `video_delete_jobs` and storage usage. Verify a removed clip becomes
      inaccessible in the app, its job finishes after the safe write window
      and a replacement remains playable. Check oldest due time and quarantine.

After verification, set `VIDEO_UPLOADS_ENABLED=true` on all production API
instances and redeploy. Confirm a controlled upload succeeds and monitor errors.

## Rollback

Set `VIDEO_CLEANUP_ENABLED=false` and `VIDEO_UPLOADS_ENABLED=false` on all API instances and redeploy. Existing
grants can still land. Allow finalization to drain and retain V4 and V5, the compatible
finalizer and cleanup records. Do not restart old writers over active attempts.
If reverting frontend settings, rebuild with the matching byte limit.
