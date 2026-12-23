-- name: Share :exec
INSERT INTO shared_objects (object_id, available)
VALUES (?, 1)
ON CONFLICT (object_id) DO UPDATE SET available = 1;

-- name: Unshare :exec
DELETE FROM shared_objects WHERE object_id = ?;

-- name: ListAvailable :many
SELECT object_id FROM shared_objects
WHERE available = 1 AND object_id > sqlc.arg(after_id)
ORDER BY object_id LIMIT sqlc.arg(page_size);

-- name: ListSelected :many
SELECT object_id FROM shared_objects
WHERE object_id > sqlc.arg(after_id)
ORDER BY object_id LIMIT sqlc.arg(page_size);

-- name: SetAvailability :exec
UPDATE shared_objects SET available = ? WHERE object_id = ?;
