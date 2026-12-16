CREATE TABLE IF NOT EXISTS node (
    id INTEGER PRIMARY KEY,
    entity TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS source_message (
    id INTEGER PRIMARY KEY,
    message TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS edge (
    id INTEGER PRIMARY KEY,
    from_id INTEGER NOT NULL REFERENCES node(id),
    to_id INTEGER NOT NULL REFERENCES node(id),
    relation TEXT NOT NULL,
    update_at INTEGER NOT NULL,
    source_message_id INTEGER NOT NULL REFERENCES source_message(id)
);

CREATE TABLE IF NOT EXISTS node_alias (
    node_id INTEGER NOT NULL REFERENCES node(id),
    alias TEXT NOT NULL,
    PRIMARY KEY (node_id, alias)
);

CREATE INDEX IF NOT EXISTS node_entity_idx ON node (entity);
CREATE INDEX IF NOT EXISTS node_alias_name_idx ON node_alias (alias, node_id);
CREATE INDEX IF NOT EXISTS edge_from_relation_idx ON edge (from_id, relation);
CREATE INDEX IF NOT EXISTS edge_to_idx ON edge (to_id);
CREATE INDEX IF NOT EXISTS edge_source_message_idx ON edge (source_message_id);

CREATE TRIGGER IF NOT EXISTS cleanup_source_after_delete
AFTER DELETE ON edge
BEGIN
    DELETE FROM source_message
    WHERE id = OLD.source_message_id
      AND NOT EXISTS (SELECT 1 FROM edge WHERE source_message_id = OLD.source_message_id);
END;

CREATE TRIGGER IF NOT EXISTS cleanup_source_after_update
AFTER UPDATE OF source_message_id ON edge
WHEN OLD.source_message_id <> NEW.source_message_id
BEGIN
    DELETE FROM source_message
    WHERE id = OLD.source_message_id
      AND NOT EXISTS (SELECT 1 FROM edge WHERE source_message_id = OLD.source_message_id);
END;
