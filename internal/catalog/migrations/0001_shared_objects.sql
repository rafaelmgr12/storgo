CREATE TABLE shared_objects (
 object_id TEXT PRIMARY KEY COLLATE BINARY
   CHECK(length(object_id)=64 AND object_id NOT GLOB '*[^0-9a-f]*'),
 available INTEGER NOT NULL CHECK(available IN (0,1))
) WITHOUT ROWID;

CREATE INDEX listed_objects ON shared_objects(available,object_id);
