-- name: UpsertPushSubscription :exec
INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, user_agent, consecutive_failures, last_error_at, updated_at)
VALUES ($1, $2, $3, $4, $5, 0, NULL, NOW())
ON CONFLICT (endpoint) DO UPDATE
SET user_id = EXCLUDED.user_id,
    p256dh = EXCLUDED.p256dh,
    auth = EXCLUDED.auth,
    user_agent = EXCLUDED.user_agent,
    consecutive_failures = 0,
    last_error_at = NULL,
    updated_at = NOW();

-- name: DeletePushSubscriptionByOwner :exec
DELETE FROM push_subscriptions
WHERE endpoint = $1 AND user_id = $2;

-- name: DeletePushSubscriptionByEndpoint :exec
DELETE FROM push_subscriptions
WHERE endpoint = $1;

-- name: PrunePushSubscription :execrows
DELETE FROM push_subscriptions
WHERE endpoint = $1 AND consecutive_failures >= 5;

-- name: ListPushTargetsForRoom :many
SELECT
    ps.user_id,
    ps.endpoint,
    ps.p256dh,
    ps.auth,
    ps.consecutive_failures
FROM push_subscriptions ps
JOIN users u ON u.id = ps.user_id
WHERE ps.user_id <> sqlc.arg(sender_id)::uuid
    AND (NOT sqlc.arg(staff_only)::boolean OR u.role IN ('mod', 'admin'))
    AND (NOT sqlc.arg(restrict_to_users)::boolean OR ps.user_id = ANY(sqlc.arg(user_ids)::uuid[]));

-- name: RecordPushFailure :one
UPDATE push_subscriptions
SET consecutive_failures = consecutive_failures + 1,
    last_error_at = NOW(),
    updated_at = NOW()
WHERE endpoint = $1
RETURNING consecutive_failures;

-- name: ResetPushFailure :exec
UPDATE push_subscriptions
SET consecutive_failures = 0,
    last_error_at = NULL,
    updated_at = NOW()
WHERE endpoint = $1
    AND (consecutive_failures > 0 OR last_error_at IS NOT NULL);
