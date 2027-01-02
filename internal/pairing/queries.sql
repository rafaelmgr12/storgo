-- name: GetSelf :one
SELECT fingerprint FROM self WHERE id = 1;

-- name: SetSelf :exec
INSERT INTO self (id, fingerprint) VALUES (1, ?)
ON CONFLICT (id) DO UPDATE SET fingerprint = excluded.fingerprint;
