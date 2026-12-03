-- +goose Up
CREATE EXTENSION IF NOT EXISTS unaccent;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION immutable_unaccent(input text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT
    SET search_path = public
    AS $$ SELECT public.unaccent('public.unaccent'::regdictionary, input) $$;
-- +goose StatementEnd

SET lock_timeout = '5s';
CREATE INDEX IF NOT EXISTS users_username_normalized_idx ON users (lower(immutable_unaccent(username)));
RESET lock_timeout;

-- +goose Down
SET lock_timeout = '5s';
DROP INDEX IF EXISTS users_username_normalized_idx;
RESET lock_timeout;
DROP FUNCTION IF EXISTS immutable_unaccent(text);
