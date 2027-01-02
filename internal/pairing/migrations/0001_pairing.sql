-- Key of this node. An empty fingerprint adopts the next one.
CREATE TABLE self (
 id INTEGER PRIMARY KEY CHECK(id=1),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint) IN (0,64) AND fingerprint NOT GLOB '*[^0-9a-f]*')
);

-- Devices that the source approved. Times are Unix seconds, 0 until they
-- happen. A device has access only after paired_at and before revoked_at.
CREATE TABLE devices (
 pairing_id TEXT PRIMARY KEY CHECK(length(pairing_id)=64 AND pairing_id NOT GLOB '*[^0-9a-f]*'),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64 AND fingerprint NOT GLOB '*[^0-9a-f]*'),
 node_id TEXT NOT NULL CHECK(length(node_id)=64 AND node_id NOT GLOB '*[^0-9a-f]*'),
 folder_id TEXT NOT NULL CHECK(length(folder_id)=64 AND folder_id NOT GLOB '*[^0-9a-f]*'),
 created_at INTEGER NOT NULL CHECK(created_at>0),
 paired_at INTEGER NOT NULL DEFAULT 0 CHECK(paired_at>=0),
 revoked_at INTEGER NOT NULL DEFAULT 0 CHECK(revoked_at>=0)
) WITHOUT ROWID;

-- At most one device is pending or paired.
CREATE UNIQUE INDEX current_device ON devices(revoked_at) WHERE revoked_at = 0;

-- The source that the destination joins or joined. Only a joining row has a
-- secret, and only a paired one knows the node ID.
CREATE TABLE remote (
 id INTEGER PRIMARY KEY CHECK(id=1),
 attempt_id TEXT NOT NULL CHECK(length(attempt_id)=64),
 state TEXT NOT NULL CHECK(state IN ('joining','paired')),
 address TEXT NOT NULL CHECK(address<>''),
 fingerprint TEXT NOT NULL CHECK(length(fingerprint)=64 AND fingerprint NOT GLOB '*[^0-9a-f]*'),
 node_id TEXT NOT NULL CHECK(length(node_id)=64*(state='paired') AND node_id NOT GLOB '*[^0-9a-f]*'),
 secret BLOB NOT NULL CHECK(length(secret)=16*(state='joining')),
 created_at INTEGER NOT NULL CHECK(created_at>0)
);
