-- +goose Up

-- The server collections whose watch order a profile is following, set when it
-- plays one. Next Up follows the most recently followed order holding a title.
CREATE TABLE library_collection_watch_order_follows (
    user_id integer NOT NULL,
    profile_id text NOT NULL,
    collection_id text NOT NULL REFERENCES library_collections (id) ON DELETE CASCADE,
    followed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, profile_id, collection_id),
    CONSTRAINT library_collection_watch_order_follows_profile_fkey FOREIGN KEY (user_id, profile_id)
        REFERENCES user_profiles (user_id, id) ON DELETE CASCADE
);

CREATE INDEX library_collection_watch_order_follows_collection_idx
    ON library_collection_watch_order_follows (collection_id);

-- +goose Down
DROP TABLE library_collection_watch_order_follows;
