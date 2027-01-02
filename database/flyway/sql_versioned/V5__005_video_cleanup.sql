set search_path to fitlytics, public;

create index video_delete_due on video_delete_jobs (due_at) where state = 'pending';
create index video_delete_lease on video_delete_jobs (lease_until) where state = 'running';
create index video_upload_lease on video_upload_attempts (lease_until) where state = 'verifying';
create index set_video_live_key on set_videos (storage_key) where deleted_at is null;

alter table video_objects add column legacy_owner_id uuid;
update video_objects o set legacy_owner_id = v.user_id
from set_videos v where o.kind = 'legacy' and o.storage_key = v.storage_key and v.status = 'ready'
    and split_part(v.storage_key, '/', 2) = v.user_id::text;

create function queue_removed_video() returns trigger language plpgsql
set search_path = fitlytics, pg_catalog as $$
begin
    -- Normal app deletes already queued the key in uploadTx.remove.
    if tg_op = 'UPDATE' and exists (
        select 1 from video_delete_jobs where storage_key = old.storage_key
    ) then return new; end if;

    -- Untracked and unverified rows need inspection, never a guessed identity.
    insert into video_objects(storage_key, kind, size_bytes, state, delete_after)
    values (old.storage_key, 'legacy', nullif(old.size_bytes, 0), 'inspect', now())
    on conflict (storage_key) do update set state = 'retired', updated_at = now()
        where video_objects.state = 'live';

    insert into video_delete_jobs(storage_key, due_at, state)
    select storage_key, greatest(now(), delete_after),
           case when state = 'retired' then 'pending' else 'quarantined' end
    from video_objects where storage_key = old.storage_key and state <> 'deleted'
    on conflict (storage_key) do update set due_at = greatest(video_delete_jobs.due_at, excluded.due_at)
        where video_delete_jobs.state = 'pending';
    if tg_op = 'DELETE' then return old; end if;
    return new;
end $$;

create trigger queue_video_soft_delete after update of deleted_at on set_videos
    for each row when (old.deleted_at is null and new.deleted_at is not null)
    execute function queue_removed_video();
create trigger queue_video_hard_delete before delete on set_videos
    for each row execute function queue_removed_video();

create table video_inventory_runs (
    id uuid primary key,
    target text not null,
    started_at timestamptz not null default now(),
    completed_at timestamptz,
    cursor_token text not null default '',
    lease_until timestamptz,
    generation bigint not null default 0,
    listed bigint not null default 0,
    anomalies bigint not null default 0,
    stuck bigint not null default 0,
    failure text
);
create unique index video_inventory_active on video_inventory_runs ((true)) where completed_at is null;
create index video_inventory_latest on video_inventory_runs (started_at desc);

create table video_inventory_items (
    run_id uuid not null references video_inventory_runs(id) on delete cascade,
    storage_key text not null,
    size_bytes bigint,
    finding text,
    primary key (run_id, storage_key)
);
create index video_inventory_history on video_inventory_items(storage_key, finding);
