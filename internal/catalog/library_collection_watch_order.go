package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// MaxWatchOrderEntries bounds one collection's watch order.
const MaxWatchOrderEntries = 500

// WatchOrderEntry is one step of a collection's watch order: a movie, or one
// season or episode of a series.
type WatchOrderEntry struct {
	MediaItemID  string
	SeasonNumber *int
	EpisodeID    string
}

// markContinuingSeasons sets "continues" on collection $1's step of each show's
// highest listed season when no later season has a file yet.
const markContinuingSeasons = `
	UPDATE library_collection_watch_order w SET continues = true
	WHERE w.collection_id = $1 AND w.season_number > 0
	  AND w.season_number = (SELECT MAX(o.season_number) FROM library_collection_watch_order o
		  WHERE o.collection_id = w.collection_id AND o.media_item_id = w.media_item_id)
	  AND NOT EXISTS (SELECT 1 FROM episodes e
		  JOIN media_files mf ON mf.episode_id = e.content_id AND mf.missing_since IS NULL
		  WHERE e.series_id = w.media_item_id AND e.season_number > w.season_number)`

// WatchOrderItem is one movie or episode of a watch order, as one viewer can
// play it.
type WatchOrderItem struct {
	// EntryIndex is the position of the entry this item belongs to.
	EntryIndex    int
	ContentID     string
	Type          string // "movie" or "episode"
	Title         string
	SeriesID      string
	SeriesTitle   string
	SeasonNumber  *int
	EpisodeNumber *int
	// Playable is false for an item with no file the viewer can play.
	Playable bool
}

// WatchOrderError says why one submitted entry was refused.
type WatchOrderError struct {
	Index  int
	Reason string
}

func (e *WatchOrderError) Error() string {
	return fmt.Sprintf("watch order entry %d: %s", e.Index, e.Reason)
}

// WatchOrder returns a manual collection's watch order, leaving out entries
// whose title is no longer in the collection.
func (r *LibraryCollectionRepository) WatchOrder(ctx context.Context, collectionID string) ([]WatchOrderEntry, error) {
	var collectionType string
	err := r.pool.QueryRow(ctx, `SELECT collection_type FROM library_collections WHERE id = $1`, collectionID).Scan(&collectionType)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrLibraryCollectionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading collection %s: %w", collectionID, err)
	}
	if collectionType != libraryCollectionTypeManual {
		return nil, ErrLibraryCollectionNotManual
	}
	return loadWatchOrder(ctx, r.pool, collectionID)
}

// WatchOrderTitle is a movie or series a collection holds, which its watch
// order can place.
type WatchOrderTitle struct {
	ContentID string
	Type      string
	Title     string
	Year      int
}

// WatchOrderTitles lists every title of a collection in its own order. It is
// the administrator's list: no profile's restrictions narrow it.
func (r *LibraryCollectionRepository) WatchOrderTitles(ctx context.Context, collectionID string) ([]WatchOrderTitle, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT mi.content_id, mi.type, mi.title, COALESCE(mi.year, 0)
		FROM library_collection_items i
		JOIN media_items mi ON mi.content_id = i.media_item_id
		WHERE i.collection_id = $1
		ORDER BY i.position, mi.content_id`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("listing watch order titles: %w", err)
	}
	titles, err := pgx.CollectRows(rows, pgx.RowToStructByPos[WatchOrderTitle])
	if err != nil {
		return nil, fmt.Errorf("listing watch order titles: %w", err)
	}
	return titles, nil
}

// watchOrderSteps is the common table expression "steps": collection $1's
// stored steps for titles it still holds, then the seasons added on their own.
// A show whose step "continues" (see markContinuingSeasons) gains each later
// season once it has a file, at the end of the order, unless an episode of that
// season is already listed. Specials and movies are never added.
const watchOrderSteps = `
	stored AS (
		SELECT w.position, w.media_item_id, w.season_number, w.episode_id, w.continues
		FROM library_collection_watch_order w
		JOIN library_collection_items i ON i.collection_id = w.collection_id AND i.media_item_id = w.media_item_id
		WHERE w.collection_id = $1
	), listed AS (
		SELECT media_item_id, MIN(position) AS first_position, MAX(season_number) AS highest
		FROM stored
		GROUP BY media_item_id
		HAVING bool_or(continues)
	), newer AS (
		SELECT DISTINCT listed.first_position, e.series_id AS media_item_id, e.season_number
		FROM listed
		JOIN episodes e ON e.series_id = listed.media_item_id AND e.season_number > listed.highest
		WHERE EXISTS (SELECT 1 FROM media_files mf WHERE mf.episode_id = e.content_id AND mf.missing_since IS NULL)
		  AND NOT EXISTS (
			  SELECT 1 FROM stored
			  JOIN episodes picked ON picked.content_id = stored.episode_id
			  WHERE picked.series_id = e.series_id AND picked.season_number = e.season_number
		  )
	), steps AS (
		SELECT position, media_item_id, season_number, episode_id FROM stored
		UNION ALL
		(SELECT (SELECT MAX(position) FROM stored) + (row_number() OVER (ORDER BY first_position, season_number))::integer,
			media_item_id, season_number, NULL
		FROM newer
		ORDER BY 1
		LIMIT GREATEST(500 - (SELECT COUNT(*) FROM stored), 0))
	)`

func loadWatchOrder(ctx context.Context, q rowQuerier, collectionID string) ([]WatchOrderEntry, error) {
	rows, err := q.Query(ctx, `WITH `+watchOrderSteps+`
		SELECT media_item_id, season_number, COALESCE(episode_id, '') FROM steps ORDER BY position`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("loading watch order: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (WatchOrderEntry, error) {
		var entry WatchOrderEntry
		err := row.Scan(&entry.MediaItemID, &entry.SeasonNumber, &entry.EpisodeID)
		return entry, err
	})
}

// ReplaceWatchOrder stores a manual collection's complete watch order; an
// empty list removes it. A title the collection does not hold yet is added to
// it. Titles already in the collection stay, whether or not the order names
// them.
func (r *LibraryCollectionRepository) ReplaceWatchOrder(ctx context.Context, collectionID string, entries []WatchOrderEntry) error {
	if len(entries) > MaxWatchOrderEntries {
		return &WatchOrderError{Index: MaxWatchOrderEntries, Reason: "too many entries"}
	}
	return (libraryCollectionMutation{pool: r.pool, collectionID: collectionID}).run(ctx, nil, func(tx pgx.Tx) error {
		legacyLibraryID, err := lockManualLibraryCollection(ctx, tx, collectionID)
		if err != nil {
			return err
		}
		titles, err := checkWatchOrderEntries(ctx, tx, entries)
		if err != nil {
			return err
		}
		eligible, _, err := eligibleManualItemsInTx(ctx, tx, collectionID, legacyLibraryID, titles)
		if err != nil {
			return err
		}
		for index, entry := range entries {
			if !slices.Contains(eligible, entry.MediaItemID) {
				return &WatchOrderError{Index: index, Reason: "title is not in this collection's libraries"}
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO library_collection_items (collection_id, media_item_id, position, source_rank)
			SELECT $1, w.id, COALESCE((SELECT MAX(position) FROM library_collection_items WHERE collection_id = $1), -1) + w.ord, 0
			FROM unnest($2::text[]) WITH ORDINALITY AS w(id, ord)
			ON CONFLICT (collection_id, media_item_id) DO NOTHING`, collectionID, titles); err != nil {
			return fmt.Errorf("adding watch order titles: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM library_collection_watch_order WHERE collection_id = $1`, collectionID); err != nil {
			return fmt.Errorf("clearing watch order: %w", err)
		}
		for position, entry := range entries {
			if _, err := tx.Exec(ctx, `
				INSERT INTO library_collection_watch_order (collection_id, position, media_item_id, season_number, episode_id)
				VALUES ($1, $2, $3, $4, NULLIF($5, ''))`,
				collectionID, position, entry.MediaItemID, entry.SeasonNumber, entry.EpisodeID); err != nil {
				return fmt.Errorf("storing watch order: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, markContinuingSeasons, collectionID); err != nil {
			return fmt.Errorf("marking continuing seasons: %w", err)
		}
		return nil
	})
}

// checkWatchOrderEntries validates entries against the catalog and returns the
// titles they name, each once, in order of first appearance. A movie is named
// alone; a series is named with one of its seasons or episodes, so nothing
// plays twice.
func checkWatchOrderEntries(ctx context.Context, tx pgx.Tx, entries []WatchOrderEntry) ([]string, error) {
	seen := make(map[string]bool, len(entries))
	seasons := make(map[string]bool, len(entries))
	titles := make([]string, 0, len(entries))
	listed := make(map[string]bool, len(entries))
	episodeSeasons := make([]string, len(entries))
	for index, entry := range entries {
		refuse := func(reason string) error { return &WatchOrderError{Index: index, Reason: reason} }
		if entry.SeasonNumber != nil && entry.EpisodeID != "" {
			return nil, refuse("name a season or an episode, not both")
		}
		var itemType string
		err := tx.QueryRow(ctx, `SELECT type FROM media_items WHERE content_id = $1`, entry.MediaItemID).Scan(&itemType)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, refuse("title does not exist")
		}
		if err != nil {
			return nil, fmt.Errorf("loading watch order title: %w", err)
		}
		key := entry.MediaItemID
		switch {
		case itemType == AdminCatalogTypeMovie:
			if entry.SeasonNumber != nil || entry.EpisodeID != "" {
				return nil, refuse("a movie has no seasons or episodes")
			}
		case itemType != AdminCatalogTypeSeries:
			return nil, refuse("only movies, seasons and episodes can be ordered")
		case entry.SeasonNumber != nil:
			var found bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM episodes WHERE series_id = $1 AND season_number = $2)`,
				entry.MediaItemID, *entry.SeasonNumber).Scan(&found); err != nil {
				return nil, fmt.Errorf("loading watch order season: %w", err)
			}
			if !found {
				return nil, refuse("the series has no such season")
			}
			key = watchOrderSeasonKey(entry.MediaItemID, *entry.SeasonNumber)
			seasons[key] = true
		case entry.EpisodeID != "":
			var season int
			err := tx.QueryRow(ctx, `SELECT season_number FROM episodes WHERE content_id = $1 AND series_id = $2`,
				entry.EpisodeID, entry.MediaItemID).Scan(&season)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, refuse("the series has no such episode")
			}
			if err != nil {
				return nil, fmt.Errorf("loading watch order episode: %w", err)
			}
			episodeSeasons[index] = watchOrderSeasonKey(entry.MediaItemID, season)
			key = entry.EpisodeID
		default:
			return nil, refuse("a series needs a season or an episode")
		}
		if seen[key] {
			return nil, refuse("listed twice")
		}
		seen[key] = true
		if !listed[entry.MediaItemID] {
			listed[entry.MediaItemID] = true
			titles = append(titles, entry.MediaItemID)
		}
	}
	for index, season := range episodeSeasons {
		if seasons[season] {
			return nil, &WatchOrderError{Index: index, Reason: "its season is already listed"}
		}
	}
	return titles, nil
}

func watchOrderSeasonKey(seriesID string, season int) string {
	return seriesID + "\x00" + strconv.Itoa(season)
}

// WatchOrderItems expands a collection's watch order into the movies and
// episodes the viewer can play, in order. visible lists the collection's
// titles the viewer may see; entries of any other title are left out. Movies
// and episodes without a playable file are returned with Playable false.
func (r *LibraryCollectionRepository) WatchOrderItems(ctx context.Context, collectionID string, visible []string, access AccessFilter) ([]WatchOrderItem, error) {
	args := []any{collectionID, visible}
	fileAccess, args := MediaFileAccessSQL("mf", access, args)
	movieFile := strings.Join(append([]string{"mf.content_id = mi.content_id", playableFileExists}, fileAccess...), " AND ")
	bind := func(value any) int {
		args = append(args, value)
		return len(args)
	}
	episodeFile := episodePlayableSQL("e.content_id", access, bind)
	ownFile := strings.Join(append([]string{"mf.episode_id = e.content_id", playableFileExists}, mediaFileAccessConditions("mf", access, bind)...), " AND ")
	spanningFile := strings.Join(append([]string{"covered.content_id = e.content_id"}, mediaFileAccessConditions("mf", access, bind)...), " AND ")

	rows, err := r.pool.Query(ctx, `
		WITH `+watchOrderSteps+`, entries AS MATERIALIZED (
			SELECT position, media_item_id, season_number, episode_id
			FROM steps
			WHERE media_item_id = ANY($2::text[])
		)
		SELECT position, content_id, type, title, series_id, series_title, season_number, episode_number, file_head, playable
		FROM (
			SELECT en.position, mi.content_id, 'movie' AS type, mi.title, '' AS series_id, '' AS series_title,
				NULL::integer AS season_number, NULL::integer AS episode_number, '' AS file_head,
				EXISTS (SELECT 1 FROM media_files mf WHERE `+movieFile+`) AS playable
			FROM entries en
			JOIN media_items mi ON mi.content_id = en.media_item_id AND mi.type = 'movie'
			UNION ALL
			SELECT en.position, e.content_id, 'episode', COALESCE(e.title, ''), e.series_id, si.title,
				e.season_number, e.episode_number,
				CASE WHEN EXISTS (SELECT 1 FROM media_files mf WHERE `+ownFile+`) THEN ''
				ELSE COALESCE((SELECT first.content_id FROM episodes covered`+spannedEpisodeJoinSQL+`
					WHERE `+spanningFile+`
					ORDER BY first.episode_number LIMIT 1), '') END,
				`+episodeFile+`
			FROM entries en
			JOIN episodes e ON e.series_id = en.media_item_id
				AND (e.season_number = en.season_number OR e.content_id = en.episode_id)
			JOIN media_items si ON si.content_id = e.series_id AND si.type = 'series'
		) run
		ORDER BY position, season_number, episode_number, content_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("expanding watch order: %w", err)
	}
	// An episode served only by a multi-episode file that an earlier item of
	// the run already plays is left out, so no file plays twice.
	heads := map[string]string{}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (WatchOrderItem, error) {
		var item WatchOrderItem
		var head string
		err := row.Scan(&item.EntryIndex, &item.ContentID, &item.Type, &item.Title,
			&item.SeriesID, &item.SeriesTitle, &item.SeasonNumber, &item.EpisodeNumber, &head, &item.Playable)
		if head != "" && item.Playable {
			heads[item.ContentID] = head
		}
		return item, err
	})
	if err != nil {
		return nil, fmt.Errorf("expanding watch order: %w", err)
	}
	listed := make(map[string]bool, len(items))
	for _, item := range items {
		listed[item.ContentID] = true
	}
	return slices.DeleteFunc(items, func(item WatchOrderItem) bool { return listed[heads[item.ContentID]] }), nil
}
