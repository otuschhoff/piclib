CREATE TABLE similarity_bands_near (
    recipe TEXT NOT NULL,
    band INTEGER NOT NULL CHECK(band BETWEEN 0 AND 4),
    value INTEGER NOT NULL CHECK(value BETWEEN 0 AND 8191),
    file_id INTEGER NOT NULL REFERENCES similarity_descriptors(file_id) ON DELETE CASCADE,
    PRIMARY KEY(recipe,band,value,file_id),
    UNIQUE(file_id,band)
) STRICT, WITHOUT ROWID;

CREATE TABLE similarity_clusters (
    cluster_id INTEGER PRIMARY KEY AUTOINCREMENT,
    recipe TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('resized_recompressed','near_identical')),
    member_count INTEGER NOT NULL CHECK(member_count>=2),
    max_pixels INTEGER NOT NULL CHECK(max_pixels>=0),
    reclaimable_bytes INTEGER NOT NULL CHECK(reclaimable_bytes>=0),
    updated_ns INTEGER NOT NULL
) STRICT;
CREATE INDEX similarity_cluster_rank ON similarity_clusters(recipe,reclaimable_bytes DESC,cluster_id ASC);

CREATE TABLE similarity_cluster_members (
    cluster_id INTEGER NOT NULL REFERENCES similarity_clusters(cluster_id) ON DELETE CASCADE,
    file_id INTEGER NOT NULL REFERENCES file_instances(id) ON DELETE CASCADE,
    pixel_area INTEGER NOT NULL CHECK(pixel_area>=0),
    size_bytes INTEGER NOT NULL CHECK(size_bytes>=0),
    is_highest_res INTEGER NOT NULL CHECK(is_highest_res IN (0,1)),
    PRIMARY KEY(cluster_id,file_id)
) STRICT, WITHOUT ROWID;
