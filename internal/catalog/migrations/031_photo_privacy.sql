ALTER TABLE photos ADD COLUMN private INTEGER NOT NULL DEFAULT 0 CHECK(private IN (0,1));
CREATE INDEX photos_privacy ON photos(private,id) WHERE deleted=0;
ALTER TABLE library_info ADD COLUMN privacy_revision INTEGER NOT NULL DEFAULT 1;
