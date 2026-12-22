-- +goose Up

-- A library collection's watch order: movies, whole seasons and single
-- episodes, in the order to play them. A collection without rows here has no
-- watch order. library_collection_items still says which titles the collection
-- holds, so a row whose title has left the collection is ignored.
-- media_item_id and episode_id carry no foreign key: silo_rename_content_ids
-- moves them with every other column of those names.
CREATE TABLE library_collection_watch_order (
    collection_id text NOT NULL REFERENCES library_collections (id) ON DELETE CASCADE,
    position integer NOT NULL,
    -- The movie or series.
    media_item_id text NOT NULL,
    -- For a series, exactly one of these names what plays.
    season_number integer,
    episode_id text,
    PRIMARY KEY (collection_id, position),
    CONSTRAINT library_collection_watch_order_unit_check
        CHECK (season_number IS NULL OR episode_id IS NULL)
);

CREATE INDEX library_collection_watch_order_item_idx ON library_collection_watch_order (media_item_id);

-- +goose Down
DROP TABLE library_collection_watch_order;
