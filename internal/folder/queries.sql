-- name: GetBinding :one
SELECT role, root_id, folder_id, seen_folder_id, receipts_from FROM binding WHERE id = 1;

-- name: CreateBinding :exec
INSERT INTO binding (id, role, root_id, folder_id, seen_folder_id) VALUES (1, ?, ?, ?, '');

-- name: SetReceiptsFrom :exec
UPDATE binding SET receipts_from = ? WHERE id = 1;

-- name: ForgetReceipts :exec
UPDATE source_revisions SET outcome = '', reason = '', confirmed_at = 0 WHERE outcome <> '';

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

-- name: IsPublished :one
SELECT EXISTS (
  SELECT 1 FROM source_files f JOIN binding b ON b.folder_id = sqlc.arg(folder_id)
  WHERE f.listed = 1 AND f.revision > 0 AND f.object_id = sqlc.arg(object_id)
) AS published;

-- name: ListUnconfirmed :many
SELECT f.path, f.revision, f.object_id, f.size FROM source_files f
JOIN source_revisions r ON r.path = f.path AND r.revision = f.revision
WHERE f.listed = 1 AND r.outcome IN ('', 'blocked') AND f.path > sqlc.arg(after)
ORDER BY f.path LIMIT sqlc.arg(page_size);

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

-- name: CountSourceStates :many
SELECT CAST(CASE WHEN f.problem <> '' THEN 'not_synced' WHEN r.outcome = '' THEN 'waiting'
  ELSE r.outcome END AS TEXT) AS state, count(*) AS files
FROM source_files f LEFT JOIN source_revisions r ON r.path = f.path AND r.revision = f.revision
WHERE f.listed = 1 GROUP BY 1;

-- name: ListSourceStatus :many
SELECT f.path, f.revision, f.problem,
  CAST(coalesce(r.outcome, '') AS TEXT) AS outcome, CAST(coalesce(r.reason, '') AS TEXT) AS reason,
  CAST(coalesce(s.revision, 0) AS INTEGER) AS saved_revision,
  CAST(coalesce(s.confirmed_at, 0) AS INTEGER) AS saved_at
FROM source_files f
LEFT JOIN source_revisions r ON r.path = f.path AND r.revision = f.revision
LEFT JOIN source_revisions s ON s.path = f.path AND s.revision = (
  SELECT max(m.revision) FROM source_revisions m
  WHERE m.path = f.path AND m.outcome IN ('saved', 'conflict'))
WHERE f.listed = 1 AND f.path > sqlc.arg(after)
ORDER BY f.path LIMIT sqlc.arg(page_size);

-- name: CountDestStates :many
SELECT CAST(CASE WHEN outcome = '' THEN 'waiting' ELSE outcome END AS TEXT) AS state,
  count(*) AS files, CAST(sum(receipt_pending) AS INTEGER) AS pending
FROM dest_files GROUP BY 1;

-- name: ListDestStatus :many
SELECT * FROM dest_files WHERE path > sqlc.arg(after) ORDER BY path LIMIT sqlc.arg(page_size);
