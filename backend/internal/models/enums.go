package models

type SortOrder string

const (
	SortAsc  SortOrder = "asc"
	SortDesc SortOrder = "desc"
)

// Values of the set_type enum.
const (
	SetTypeWarmup = "warmup"
)

// Values of set_logs.state.
const (
	SetLogPending   = "pending"
	SetLogCompleted = "completed"
	SetLogSkipped   = "skipped"
)

// Values of sessions.state.
const (
	SessionPlanned    = "planned"
	SessionInProgress = "in_progress"
	SessionCompleted  = "completed"
)

// Values of set_videos.status.
const (
	VideoPending = "pending"
	VideoReady   = "ready"
	VideoFailed  = "failed"
)

const (
	UploadPending   = "pending"
	UploadVerifying = "verifying"
	UploadPublished = "published"
	UploadExpired   = "expired"
	UploadFailed    = "failed"
	UploadCanceled  = "canceled"
	UploadLegacy    = "legacy"
)

const (
	VideoObjectReserved = "reserved"
	VideoObjectLive     = "live"
	VideoObjectRetired  = "retired"
	VideoObjectDeleted  = "deleted"
	VideoObjectInspect  = "inspect"
)

const (
	VideoKindStaging   = "staging"
	VideoKindPermanent = "permanent"
	VideoKindLegacy    = "legacy"
)

const (
	VideoDeletePending     = "pending"
	VideoDeleteRunning     = "running"
	VideoDeleteDone        = "done"
	VideoDeleteQuarantined = "quarantined"
)
