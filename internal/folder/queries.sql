-- name: Bind :exec
INSERT INTO binding (one, role, root_id, folder_id) VALUES (1, ?, ?, ?);

-- name: GetBinding :one
SELECT role, root_id, folder_id FROM binding;
