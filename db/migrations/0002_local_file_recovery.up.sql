-- Host-local evidence. These tables are intentionally outside the portable backup schema.
CREATE TABLE file_publications (
    operation_id TEXT NOT NULL,
    entry_key TEXT NOT NULL,
    parent_path TEXT NOT NULL,
    parent_identity TEXT NOT NULL,
    directory_identity TEXT NOT NULL,
    partial_name TEXT NOT NULL,
    file_identity TEXT NOT NULL,
    PRIMARY KEY (operation_id, entry_key, parent_path)
);

CREATE TABLE private_file_effects (
    kind TEXT NOT NULL CHECK (kind IN ('preview','upload','materialization')),
    locator TEXT NOT NULL,
    file_identity TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    size_bytes BIGINT NOT NULL CHECK (size_bytes >= 0),
    cleanup BOOLEAN NOT NULL,
    error_code TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (kind, locator)
);
CREATE INDEX private_file_cleanup_pending ON private_file_effects(kind, locator) WHERE cleanup;

-- The converter may leave an incomplete private workspace at process exit.
CREATE TABLE preview_workspaces (
    name TEXT PRIMARY KEY,
    directory_identity TEXT NOT NULL,
    source_name TEXT NOT NULL,
    source_identity TEXT NOT NULL,
    output_identity TEXT NOT NULL DEFAULT ''
);
