-- name: CreateUser :one
INSERT INTO users (
  username,
  hashed_password,
  full_name,
  email
) VALUES (
  $1, $2, $3, $4
) RETURNING *;

-- name: GetUser :one
SELECT * FROM users
WHERE username = $1 LIMIT 1;

-- name: UpdateUser :one
UPDATE users
SET
  hashed_password = COALESCE(sqlc.narg(hashed_password), hashed_password),
  password_changed_at = COALESCE(sqlc.narg(password_changed_at), password_changed_at),
  full_name = COALESCE(sqlc.narg(full_name), full_name),
  email = COALESCE(sqlc.narg(email), email),
  -- a new email address is not verified until it is verified again
  is_email_verified = CASE
    WHEN sqlc.narg(email)::varchar IS NOT NULL AND sqlc.narg(email)::varchar IS DISTINCT FROM email THEN FALSE
    ELSE is_email_verified
  END
WHERE
  username = sqlc.arg(username)
RETURNING *;

-- name: MarkEmailVerified :one
-- Only succeeds if the user still has the address the code was sent to.
UPDATE users
SET is_email_verified = TRUE
WHERE username = @username AND email = @email
RETURNING *;
