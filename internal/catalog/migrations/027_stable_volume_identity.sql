ALTER TABLE authorized_roots ADD COLUMN volume_uuid TEXT NOT NULL DEFAULT '';
ALTER TABLE scan_runs ADD COLUMN repair_device_changes INTEGER NOT NULL DEFAULT 0 CHECK(repair_device_changes IN (0,1));
CREATE INDEX observation_stable_identity ON file_observations(
    coalesce(json_extract(signature,'$.VolumeUUID'),device),inode,birth
);
CREATE INDEX scan_entry_stable_identity ON scan_entries(
    job_id,epoch,
    coalesce(json_extract(signature,'$.VolumeUUID'),CAST(json_extract(signature,'$.Identity.Device') AS TEXT)),
    json_extract(signature,'$.Identity.Inode'),json_extract(signature,'$.Birth')
);
