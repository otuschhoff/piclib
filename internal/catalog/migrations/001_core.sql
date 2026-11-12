CREATE TABLE library_info (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    uuid TEXT NOT NULL UNIQUE CHECK (length(uuid) = 36),
    timezone TEXT NOT NULL DEFAULT 'UTC',
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0)
) STRICT;

CREATE TABLE roots (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id > 0),
    path TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('reference', 'managed')),
    case_sensitive INTEGER NOT NULL CHECK (case_sensitive IN (0, 1)),
    normalization TEXT NOT NULL CHECK (normalization IN ('none', 'NFC'))
) STRICT;

CREATE TABLE photos (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id > 0),
    description TEXT NOT NULL,
    preferred_version_id INTEGER,
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0),
    deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    FOREIGN KEY (id, preferred_version_id) REFERENCES photo_versions(photo_id, id)
) STRICT;

CREATE TABLE photo_versions (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id > 0),
    photo_id INTEGER NOT NULL REFERENCES photos(id),
    number INTEGER NOT NULL CHECK (number > 0),
    title TEXT NOT NULL,
    preferred_representation_id INTEGER,
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (photo_id, number),
    UNIQUE (photo_id, id),
    FOREIGN KEY (id, preferred_representation_id) REFERENCES representations(version_id, id)
) STRICT;

CREATE TABLE representations (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id > 0),
    version_id INTEGER NOT NULL REFERENCES photo_versions(id),
    role TEXT NOT NULL CHECK (role IN ('original', 'raw', 'rendered', 'preview')),
    format TEXT NOT NULL CHECK (format IN ('orf', 'jpeg', 'png', 'tiff')),
    width INTEGER NOT NULL CHECK (width >= 0),
    height INTEGER NOT NULL CHECK ((width = 0 AND height = 0) OR (width > 0 AND height > 0)),
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (version_id, id)
) STRICT;

CREATE TABLE file_instances (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id > 0),
    representation_id INTEGER NOT NULL REFERENCES representations(id),
    root_id INTEGER NOT NULL REFERENCES roots(id),
    relative_path TEXT NOT NULL CHECK (
        length(relative_path) > 0 AND substr(relative_path, 1, 1) != '/'
        AND instr('/' || relative_path || '/', '/../') = 0
        AND instr('/' || relative_path || '/', '/./') = 0
        AND instr(relative_path, '//') = 0 AND substr(relative_path, -1) != '/'
        AND instr(relative_path, char(0)) = 0 AND instr(relative_path, '\') = 0
    ),
    path_key TEXT NOT NULL CHECK (length(path_key) > 0),
    status TEXT NOT NULL CHECK (status IN ('present', 'missing', 'offline', 'retired')),
    size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
    modified_ns INTEGER NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0)
) STRICT;

CREATE UNIQUE INDEX file_instances_active_path ON file_instances(root_id, path_key)
    WHERE status != 'retired';
CREATE INDEX file_instances_representation ON file_instances(representation_id);
CREATE INDEX file_instances_root_status ON file_instances(root_id, status);
