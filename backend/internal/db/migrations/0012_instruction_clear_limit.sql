-- +goose Up
-- A third kind of worker instruction: forget the usage limit of one profile ("Try again now").
ALTER TABLE worker_instructions DROP CONSTRAINT worker_instructions_kind_check;
ALTER TABLE worker_instructions ADD CONSTRAINT worker_instructions_kind_check CHECK (kind IN ('add_local','remove_local','clear_limit'));

-- +goose Down
DELETE FROM worker_instructions WHERE kind = 'clear_limit';
ALTER TABLE worker_instructions DROP CONSTRAINT worker_instructions_kind_check;
ALTER TABLE worker_instructions ADD CONSTRAINT worker_instructions_kind_check CHECK (kind IN ('add_local','remove_local'));
