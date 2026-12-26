-- name: GetBinding :one
SELECT role, root_id, folder_id, seen_folder_id FROM binding WHERE id = 1;

-- name: CreateBinding :exec
INSERT INTO binding (id, role, root_id, folder_id, seen_folder_id) VALUES (1, ?, ?, ?, '');

-- name: GetSourceFile :one
SELECT * FROM source_files WHERE path = ?;

-- name: SaveSourceFile :exec
INSERT INTO source_files (path, revision, object_id, size, mtime_ns, listed, problem)
VALUES (?, ?, ?, ?, ?, 1, '')
ON CONFLICT (path) DO UPDATE SET revision = excluded.revision, object_id = excluded.object_id,
  size = excluded.size, mtime_ns = excluded.mtime_ns, listed = 1, problem = '';

-- name: AddSourceRevision :exec
INSERT INTO source_revisions (path, revision, object_id, outcome, reason, confirmed_at)
VALUES (?, ?, ?, '', '', 0);

-- name: SetSourceProblem :exec
INSERT INTO source_files (path, revision, object_id, size, mtime_ns, listed, problem)
VALUES (?, 0, '', 0, 0, 1, ?)
ON CONFLICT (path) DO UPDATE SET listed = 1, problem = excluded.problem;

-- name: SetUnreadableBetween :exec
UPDATE source_files SET problem = 'unreadable'
WHERE listed = 1 AND path > sqlc.arg(low) AND path < sqlc.arg(high);

-- name: ListEntries :many
SELECT path, revision, object_id, size FROM source_files
WHERE listed = 1 AND revision > 0 AND path > sqlc.arg(after)
ORDER BY path LIMIT sqlc.arg(page_size);

-- name: GetSourceRevision :one
SELECT * FROM source_revisions WHERE path = ? AND revision = ?;

-- name: ConfirmSourceRevision :exec
UPDATE source_revisions SET outcome = ?, reason = ?, confirmed_at = ?
WHERE path = ? AND revision = ?;

-- name: GetDestFile :one
SELECT * FROM dest_files WHERE path = ?;

-- name: SaveDestFile :exec
INSERT INTO dest_files (path, revision, object_id, delivered_id, outcome, reason, receipt_pending)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (path) DO UPDATE SET revision = excluded.revision, object_id = excluded.object_id,
  delivered_id = excluded.delivered_id, outcome = excluded.outcome, reason = excluded.reason,
  receipt_pending = excluded.receipt_pending;

-- name: GetPending :one
SELECT path, revision, object_id, previous_id, staged_name FROM dest_pending WHERE id = 1;

-- name: SetPending :exec
INSERT INTO dest_pending (id, path, revision, object_id, previous_id, staged_name)
VALUES (1, ?, ?, ?, ?, ?);

-- name: ClearPending :exec
DELETE FROM dest_pending;

-- name: SetFolderIDs :exec
UPDATE binding SET folder_id = ?, seen_folder_id = ? WHERE id = 1;

-- name: ListPendingReceipts :many
SELECT * FROM dest_files
WHERE receipt_pending = 1 AND path > sqlc.arg(after)
ORDER BY path LIMIT sqlc.arg(page_size);

-- name: ClearReceipt :exec
UPDATE dest_files SET receipt_pending = 0
WHERE path = ? AND revision = ? AND object_id = ? AND outcome = ? AND reason = ?;

-- name: ResetDestFiles :exec
UPDATE dest_files SET revision = 0, outcome = '', reason = '', receipt_pending = 0;
