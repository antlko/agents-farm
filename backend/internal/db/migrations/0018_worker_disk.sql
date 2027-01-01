-- +goose Up
-- The disk of a whole worker (protocol revision 13). A clear is now either for one
-- project (mirrors and steps, as before) or for one kind of thing on the whole worker
-- (mirrors, steps, logs, containers, images, build_cache): exactly one of the two is set.
ALTER TABLE cache_clears ALTER COLUMN project_id DROP NOT NULL;
ALTER TABLE cache_clears ADD COLUMN kind text NOT NULL DEFAULT '';
ALTER TABLE cache_clears ADD CONSTRAINT cache_clears_project_or_kind
    CHECK ((project_id IS NOT NULL AND kind = '') OR (project_id IS NULL AND kind <> ''));
-- one open clear per worker and kind
CREATE UNIQUE INDEX cache_clears_kind_uidx ON cache_clears (worker_id, kind) WHERE kind <> '';

-- +goose Down
DROP INDEX cache_clears_kind_uidx;
ALTER TABLE cache_clears DROP CONSTRAINT cache_clears_project_or_kind;
DELETE FROM cache_clears WHERE project_id IS NULL;
ALTER TABLE cache_clears DROP COLUMN kind;
ALTER TABLE cache_clears ALTER COLUMN project_id SET NOT NULL;
