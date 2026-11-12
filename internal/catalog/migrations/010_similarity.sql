CREATE TABLE similarity_descriptors (
    file_id INTEGER PRIMARY KEY REFERENCES file_instances(id),
    recipe TEXT NOT NULL CHECK(length(recipe) BETWEEN 1 AND 512),
    source_revision TEXT NOT NULL CHECK(length(source_revision)=64),
    file_revision INTEGER NOT NULL CHECK(file_revision>0),
    source_hash TEXT NOT NULL CHECK(length(source_hash)=64 AND source_hash NOT GLOB '*[^0-9a-f]*'),
    source_signature TEXT NOT NULL CHECK(json_valid(source_signature)),
    source_pipeline TEXT NOT NULL,
    descriptor BLOB NOT NULL CHECK(length(descriptor)=1744),
    provenance TEXT NOT NULL CHECK(json_valid(provenance)),
    updated_ns INTEGER NOT NULL
) STRICT;
CREATE INDEX similarity_descriptor_recipe ON similarity_descriptors(recipe,file_id);

CREATE TABLE similarity_bands (
    recipe TEXT NOT NULL,
    band INTEGER NOT NULL CHECK(band BETWEEN 0 AND 7),
    value INTEGER NOT NULL CHECK(value BETWEEN 0 AND 255),
    file_id INTEGER NOT NULL REFERENCES similarity_descriptors(file_id) ON DELETE CASCADE,
    PRIMARY KEY(recipe,band,value,file_id),
    UNIQUE(file_id,band)
) STRICT, WITHOUT ROWID;

CREATE TABLE similarity_reviews (
    file_a INTEGER NOT NULL REFERENCES file_instances(id),
    file_b INTEGER NOT NULL REFERENCES file_instances(id),
    recipe TEXT NOT NULL,
    revision_a TEXT NOT NULL CHECK(length(revision_a)=64),
    revision_b TEXT NOT NULL CHECK(length(revision_b)=64),
    decision TEXT NOT NULL CHECK(decision IN ('accepted','rejected')),
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    updated_ns INTEGER NOT NULL,
    CHECK(file_a<file_b),
    PRIMARY KEY(file_a,file_b,recipe)
) STRICT, WITHOUT ROWID;
CREATE INDEX similarity_review_b ON similarity_reviews(file_b,file_a);
