CREATE TABLE owner_credentials (
    singleton INTEGER PRIMARY KEY CHECK (singleton=1),
    password_hash TEXT NOT NULL DEFAULT '' CHECK (length(password_hash)<=256),
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision>0)
) STRICT;
INSERT INTO owner_credentials(singleton) VALUES(1);
CREATE TABLE catalog_clock (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
) STRICT;
INSERT INTO catalog_clock(singleton) VALUES(1);
CREATE TRIGGER clock_photos_insert AFTER INSERT ON photos BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_photos_update AFTER UPDATE ON photos BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_photos_delete AFTER DELETE ON photos BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_versions_insert AFTER INSERT ON photo_versions BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_versions_update AFTER UPDATE ON photo_versions BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_versions_delete AFTER DELETE ON photo_versions BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_representations_insert AFTER INSERT ON representations BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_representations_update AFTER UPDATE ON representations BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_representations_delete AFTER DELETE ON representations BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_files_insert AFTER INSERT ON file_instances BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_files_update AFTER UPDATE ON file_instances BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_files_delete AFTER DELETE ON file_instances BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_roots_insert AFTER INSERT ON roots BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_roots_update AFTER UPDATE ON roots BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_roots_delete AFTER DELETE ON roots BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_metadata_insert AFTER INSERT ON metadata_values BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_metadata_update AFTER UPDATE ON metadata_values BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_metadata_delete AFTER DELETE ON metadata_values BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_settings_insert AFTER INSERT ON library_info BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_settings_update AFTER UPDATE ON library_info BEGIN UPDATE catalog_clock SET revision=revision+1; END;
CREATE TRIGGER clock_settings_delete AFTER DELETE ON library_info BEGIN UPDATE catalog_clock SET revision=revision+1; END;
