set search_path to fitlytics, public;

-- Owner and target IDs are snapshots. Cascades must not erase quota or storage history.
create table if not exists video_upload_attempts (
    id uuid primary key,
    user_id uuid not null,
    set_log_id uuid not null,
    session_id uuid not null,
    previous_video_id uuid,
    request_id uuid not null,
    fingerprint text not null,
    staging_key text not null unique,
    size_bytes bigint not null,
    content_type text not null,
    original_name text,
    note text,
    duration_sec numeric check (duration_sec >= 0),
    created_at timestamptz not null,
    grant_expires_at timestamptz not null,
    finalize_by timestamptz not null,
    state text not null check (state in ('pending','verifying','published','failed','expired','canceled','legacy')),
    generation bigint not null default 0,
    lease_until timestamptz,
    unique (user_id, request_id),
    check (size_bytes > 0 or (state = 'legacy' and size_bytes = 0)),
    check (created_at <= grant_expires_at and grant_expires_at <= finalize_by),
    check ((state = 'verifying') = (lease_until is not null))
);

create unique index if not exists video_upload_owner_active on video_upload_attempts (user_id)
    where state in ('pending','verifying');
create unique index if not exists video_upload_set_active on video_upload_attempts (set_log_id)
    where state in ('pending','verifying');
create index if not exists video_upload_history on video_upload_attempts (user_id, created_at desc);
create index if not exists video_upload_expiry on video_upload_attempts (finalize_by)
    where state in ('pending','verifying');

create table if not exists video_objects (
    storage_key text primary key,
    attempt_id uuid references video_upload_attempts (id),
    kind text not null check (kind in ('staging','permanent','legacy')),
    size_bytes bigint check (size_bytes > 0),
    state text not null check (state in ('reserved','live','retired','deleted','inspect')),
    delete_after timestamptz not null,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);
create index if not exists video_objects_attempt on video_objects (attempt_id);

create table if not exists video_delete_jobs (
    storage_key text primary key references video_objects (storage_key),
    due_at timestamptz not null,
    state text not null default 'pending' check (state in ('pending','running','done','quarantined')),
    attempts integer not null default 0,
    generation bigint not null default 0,
    lease_until timestamptz,
    last_failure text
);

-- Run only after stopping old writers and draining outstanding grants.
-- Keep incomplete legacy objects for inspection, never sign another PUT for them.
insert into video_objects (storage_key, kind, size_bytes, state, delete_after)
select storage_key, 'legacy', nullif(size_bytes, 0),
       case when status = 'ready' then 'live' else 'inspect' end, now()
from set_videos where deleted_at is null;

insert into video_upload_attempts
    (id, user_id, set_log_id, session_id, request_id, fingerprint, staging_key,
     size_bytes, content_type, created_at, grant_expires_at, finalize_by, state)
select v.id, v.user_id, v.set_log_id, e.session_id, v.id, 'legacy', v.storage_key,
       coalesce(v.size_bytes, 0), coalesce(v.content_type, ''), v.created_at, v.created_at, v.created_at, 'legacy'
from set_videos v join set_logs l on l.id = v.set_log_id
join session_exercises e on e.id = l.session_exercise_id
where v.created_at > now() - interval '24 hours';

update set_videos set deleted_at = now() where deleted_at is null and status <> 'ready';
