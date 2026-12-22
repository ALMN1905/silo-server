package catalog

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// WatchOrderStoredStep is one stored row of a watch order, as a backup's
// restore set carries it.
type WatchOrderStoredStep struct {
	MediaItemID  string `json:"media_item_id"`
	SeasonNumber *int   `json:"season_number,omitempty"`
	EpisodeID    string `json:"episode_id,omitempty"`
	Continues    bool   `json:"continues,omitempty"`
}

// RestoreWatchOrderInTx gives a collection that has no watch order the stored
// steps of a backup. Steps of a title the collection does not hold, or of an
// episode that is not on this server, are left out. It returns how many it
// stored.
func RestoreWatchOrderInTx(ctx context.Context, tx pgx.Tx, collectionID string, steps []WatchOrderStoredStep) (int, error) {
	if len(steps) == 0 {
		return 0, nil
	}
	var has bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM library_collection_watch_order WHERE collection_id = $1)`,
		collectionID).Scan(&has); err != nil {
		return 0, fmt.Errorf("checking watch order: %w", err)
	}
	if has {
		return 0, nil
	}
	stored := 0
	for _, step := range steps {
		tag, err := tx.Exec(ctx, `
			INSERT INTO library_collection_watch_order (collection_id, position, media_item_id, season_number, episode_id, continues)
			SELECT $1, $2::integer, $3::text, $4::integer, NULLIF($5::text, ''), $6::boolean
			WHERE EXISTS (SELECT 1 FROM library_collection_items WHERE collection_id = $1 AND media_item_id = $3::text)
			  AND ($5::text = '' OR EXISTS (SELECT 1 FROM episodes WHERE content_id = $5::text AND series_id = $3::text))`,
			collectionID, stored, step.MediaItemID, step.SeasonNumber, step.EpisodeID, step.Continues)
		if err != nil {
			return 0, fmt.Errorf("restoring watch order: %w", err)
		}
		stored += int(tag.RowsAffected())
	}
	return stored, nil
}
