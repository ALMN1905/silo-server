package reattribute

import (
	"context"
	"fmt"
	"testing"
)

// Merging two rows of one episode must keep a watch order's single-episode
// step pointing at the row that stays, once.
func TestMovePairsKeepsWatchOrderEpisodeStepsDB(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	tx, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	collection := fmt.Sprintf("reattr-order-%d", env.suffix)
	from, to := collection+"-from", collection+"-to"
	var library int
	if err := tx.QueryRow(ctx, `INSERT INTO media_folders (type, name, enabled) VALUES ('series', $1, TRUE) RETURNING id`, collection).Scan(&library); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO library_collections (id, library_id, slug, title, collection_type) VALUES ($1, $2, $1, $1, 'manual')`, collection, library); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO library_collection_watch_order (collection_id, position, media_item_id, episode_id)
		VALUES ($1, 0, 'show', $2), ($1, 1, 'show', $3)`, collection, from, to); err != nil {
		t.Fatal(err)
	}

	if err := movePairs(ctx, tx, []IDPair{{From: from, To: to}}, &Report{}); err != nil {
		t.Fatal(err)
	}
	var steps []string
	if err := tx.QueryRow(ctx, `SELECT array_agg(episode_id ORDER BY position) FROM library_collection_watch_order WHERE collection_id = $1`, collection).Scan(&steps); err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0] != to {
		t.Fatalf("episode steps = %v, want only %s", steps, to)
	}
}
