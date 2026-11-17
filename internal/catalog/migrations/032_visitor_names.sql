CREATE TABLE visitor_names (
    principal_id INTEGER PRIMARY KEY REFERENCES principals(id),
    display_name TEXT NOT NULL
);
