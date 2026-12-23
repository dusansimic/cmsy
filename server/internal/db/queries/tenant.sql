-- name: InsertLocale :exec
INSERT INTO locales (code, name, is_default, position) VALUES ($1, $2, $3, $4);
