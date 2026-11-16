CREATE TABLE thumbnail_settings (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    fetch_workers INTEGER NOT NULL CHECK(fetch_workers BETWEEN 1 AND 128),
    generate_workers INTEGER NOT NULL CHECK(generate_workers BETWEEN 1 AND 128),
    revision INTEGER NOT NULL CHECK(revision>=1)
);
INSERT INTO thumbnail_settings VALUES(1,64,16,1);
