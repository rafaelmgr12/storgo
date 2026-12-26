-- Empty strings stand for values that are not known yet.
CREATE TABLE binding (
 id INTEGER PRIMARY KEY CHECK(id=1),
 role TEXT NOT NULL CHECK(role IN ('source','dest')),
 root_id TEXT NOT NULL CHECK(length(root_id)=64 AND root_id NOT GLOB '*[^0-9a-f]*'),
 folder_id TEXT NOT NULL CHECK(length(folder_id) IN (0,64) AND folder_id NOT GLOB '*[^0-9a-f]*'),
 seen_folder_id TEXT NOT NULL CHECK(length(seen_folder_id) IN (0,64) AND seen_folder_id NOT GLOB '*[^0-9a-f]*')
);

-- Revision 0 marks a file that no scan could record yet.
CREATE TABLE source_files (
 path TEXT PRIMARY KEY COLLATE BINARY,
 revision INTEGER NOT NULL CHECK(revision>=0),
 object_id TEXT NOT NULL CHECK(length(object_id)=64*(revision>0)),
 size INTEGER NOT NULL CHECK(size>=0),
 mtime_ns INTEGER NOT NULL,
 listed INTEGER NOT NULL CHECK(listed IN (0,1)),
 problem TEXT NOT NULL CHECK(problem IN ('','too_large','unreadable','unstable','object'))
) WITHOUT ROWID;

CREATE TABLE source_revisions (
 path TEXT NOT NULL COLLATE BINARY,
 revision INTEGER NOT NULL CHECK(revision>0),
 object_id TEXT NOT NULL CHECK(length(object_id)=64),
 outcome TEXT NOT NULL CHECK(outcome IN ('','saved','conflict','blocked')),
 reason TEXT NOT NULL,
 confirmed_at INTEGER NOT NULL, -- Unix nanoseconds, 0 without a receipt
 PRIMARY KEY(path, revision)
) WITHOUT ROWID;

-- Revision 0 marks a file that must be handled again under a new folder ID.
CREATE TABLE dest_files (
 path TEXT PRIMARY KEY COLLATE BINARY,
 revision INTEGER NOT NULL CHECK(revision>=0),
 object_id TEXT NOT NULL CHECK(length(object_id)=64),
 delivered_id TEXT NOT NULL CHECK(length(delivered_id) IN (0,64)),
 outcome TEXT NOT NULL CHECK(outcome IN ('','saved','conflict','blocked')),
 reason TEXT NOT NULL,
 receipt_pending INTEGER NOT NULL CHECK(receipt_pending IN (0,1))
) WITHOUT ROWID;

CREATE TABLE dest_pending (
 id INTEGER PRIMARY KEY CHECK(id=1),
 path TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 object_id TEXT NOT NULL CHECK(length(object_id)=64),
 previous_id TEXT NOT NULL CHECK(length(previous_id) IN (0,64)),
 staged_name TEXT NOT NULL
);
