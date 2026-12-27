-- +goose Up
-- The context length (tokens) a pipeline asks for when the farm loads a model on a
-- model machine: map model name -> integer, one key per name of the machine's model
-- list. A name without a key means the model server's own choice. A constant default,
-- so no row is rewritten.
ALTER TABLE llm_nodes
    ADD COLUMN model_contexts jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
ALTER TABLE llm_nodes
    DROP COLUMN model_contexts;
