-- +goose Up

-- Set on the step of a show's highest listed season when no later season had a
-- file as the order was saved: seasons that arrive after that join the order.
-- A show whose listed seasons stop short of what was already there does not
-- continue on its own.
ALTER TABLE library_collection_watch_order
    ADD COLUMN continues boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE library_collection_watch_order DROP COLUMN continues;
