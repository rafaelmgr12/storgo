-- name: GetBinding :one
SELECT role, root_id, folder_id, seen_folder_id FROM binding WHERE id = 1;

-- name: CreateBinding :exec
INSERT INTO binding (id, role, root_id, folder_id, seen_folder_id) VALUES (1, ?, ?, ?, '');
