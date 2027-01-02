-- name: GetSelf :one
SELECT fingerprint FROM self WHERE id = 1;

-- name: SetSelf :exec
INSERT INTO self (id, fingerprint) VALUES (1, ?)
ON CONFLICT (id) DO UPDATE SET fingerprint = excluded.fingerprint;

-- name: AddDevice :exec
INSERT INTO devices (pairing_id, fingerprint, node_id, folder_id, created_at) VALUES (?, ?, ?, ?, ?);

-- name: ListDevices :many
SELECT * FROM devices ORDER BY revoked_at = 0 DESC, created_at DESC, pairing_id;

-- name: GetCurrentDevice :one
SELECT * FROM devices WHERE revoked_at = 0;

-- name: MarkPaired :execrows
UPDATE devices SET paired_at = sqlc.arg(paired_at)
WHERE pairing_id = sqlc.arg(pairing_id) AND paired_at = 0 AND revoked_at = 0;

-- name: RevokeCurrent :execrows
UPDATE devices SET revoked_at = sqlc.arg(revoked_at) WHERE revoked_at = 0;
