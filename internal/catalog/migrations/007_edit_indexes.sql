CREATE INDEX metadata_edit_current ON metadata_values(photo_id, field, accepted, source_kind, source_ref, version_id, representation_id, id DESC);
CREATE INDEX metadata_edit_history ON metadata_values(photo_id, field, id DESC);
