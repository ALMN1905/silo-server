package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// watchOrderProgress is one profile's progress on an item of a watch order.
type watchOrderProgress struct {
	completed bool
	position  float64
	updatedAt time.Time
}

// watchOrderStep is where a profile stands in a watch order.
type watchOrderStep struct {
	next       *WatchOrderItem // nil when there is nothing to offer
	progress   watchOrderProgress
	anchoredAt time.Time // the latest completion
	playedAt   time.Time // the latest progress of any item
}

// followedNextUp answers Next Up for the watch orders a profile follows: the
// item after the one it finished most recently in each order. covered lists
// the series those orders now speak for, whose own next episode must not be
// offered beside it. Orders are taken newest follow first, and an order sharing
// a title with a newer one is ignored. An order with nothing finished, or
// finished to its end, leaves its series to the usual Next Up.
func (r *NextUpRepository) followedNextUp(ctx context.Context, q NextUpQuery) (rows []NextUpResult, covered []string, err error) {
	followed, err := r.pool.Query(ctx, `
		SELECT collection_id FROM library_collection_watch_order_follows
		WHERE user_id = $1 AND profile_id = $2
		ORDER BY followed_at DESC, collection_id`, q.UserID, q.ProfileID)
	if err != nil {
		return nil, nil, fmt.Errorf("listing followed watch orders: %w", err)
	}
	collectionIDs, err := pgx.CollectRows(followed, pgx.RowTo[string])
	if err != nil {
		return nil, nil, fmt.Errorf("listing followed watch orders: %w", err)
	}

	collections := NewLibraryCollectionRepository(r.pool)
	claimed := map[string]bool{}
	for _, id := range collectionIDs {
		collection, err := collections.GetByID(ctx, id)
		if errors.Is(err, ErrLibraryCollectionNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if collection.Visibility != LibraryCollectionVisibilityVisible || !CanAccessLibraryCollection(collection, q.AccessFilter) {
			continue
		}
		steps, err := loadWatchOrder(ctx, r.pool, id)
		if err != nil {
			return nil, nil, err
		}
		members := make([]string, len(steps))
		for i, step := range steps {
			members[i] = step.MediaItemID
		}
		visible, err := r.visibleTitles(ctx, members, q.AccessFilter)
		if err != nil {
			return nil, nil, err
		}
		items, err := collections.WatchOrderItems(ctx, id, visible, q.AccessFilter)
		if err != nil {
			return nil, nil, err
		}
		if slices.ContainsFunc(items, func(item WatchOrderItem) bool { return claimed[watchOrderTitle(item)] }) {
			continue
		}
		for _, item := range items {
			claimed[watchOrderTitle(item)] = true
		}
		step, err := r.nextInWatchOrder(ctx, q, items)
		if err != nil {
			return nil, nil, err
		}
		next, anchoredAt := step.next, step.anchoredAt
		if next == nil {
			continue
		}
		for _, item := range items {
			if item.SeriesID != "" && !slices.Contains(covered, item.SeriesID) {
				covered = append(covered, item.SeriesID)
			}
		}
		// A started item is Continue Watching's to offer.
		if step.progress.position > 0 || (q.DateCutoff != nil && anchoredAt.Before(*q.DateCutoff)) ||
			watchOrderDismissed(q, *next, step.playedAt) || slices.Contains(q.droppedSeriesIDs, next.SeriesID) {
			continue
		}
		// An item outside the requested libraries holds its place: the order
		// never skips past it.
		scoped := q.AccessFilter
		scoped.AllowedLibraryIDs = nextUpLibraryScope(q)
		inScope, err := r.visibleTitles(ctx, []string{watchOrderTitle(*next)}, scoped)
		if err != nil {
			return nil, nil, err
		}
		if len(inScope) == 0 {
			continue
		}
		row := NextUpResult{
			ContentID: next.ContentID, SeriesID: next.SeriesID, SeriesTitle: next.SeriesTitle,
			CompletedAt: anchoredAt, ActivityAt: anchoredAt,
		}
		if next.SeasonNumber != nil && next.EpisodeNumber != nil {
			row.SeasonNumber, row.EpisodeNumber = *next.SeasonNumber, *next.EpisodeNumber
		}
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b NextUpResult) int {
		if c := b.ActivityAt.Compare(a.ActivityAt); c != 0 {
			return c
		}
		return strings.Compare(a.ContentID, b.ContentID)
	})
	return rows, covered, nil
}

// watchOrderTitle is the movie or series an item belongs to.
func watchOrderTitle(item WatchOrderItem) string {
	if item.SeriesID != "" {
		return item.SeriesID
	}
	return item.ContentID
}

// nextInWatchOrder finds the first unfinished item after the one the profile
// finished most recently, or nil when there is none. Of items marked at the
// same instant, the later in the order counts.
func (r *NextUpRepository) nextInWatchOrder(ctx context.Context, q NextUpQuery, items []WatchOrderItem) (step watchOrderStep, err error) {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ContentID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT uwp.media_item_id, uwp.completed, uwp.position_seconds, uwp.updated_at
		FROM user_watch_progress uwp
		WHERE uwp.user_id = $1 AND uwp.profile_id = $2 AND uwp.media_item_id = ANY($3::text[])
		  AND NOT EXISTS (
			  SELECT 1 FROM user_history_hidden_items hhi
			  WHERE hhi.user_id = uwp.user_id AND hhi.profile_id = uwp.profile_id
			    AND hhi.media_item_id = uwp.media_item_id AND uwp.updated_at <= hhi.hidden_before
		  )`, q.UserID, q.ProfileID, ids)
	if err != nil {
		return step, fmt.Errorf("listing watch order progress: %w", err)
	}
	defer rows.Close()
	seen := make(map[string]watchOrderProgress, len(items))
	for rows.Next() {
		var id string
		var p watchOrderProgress
		if err := rows.Scan(&id, &p.completed, &p.position, &p.updatedAt); err != nil {
			return step, fmt.Errorf("scanning watch order progress: %w", err)
		}
		seen[id] = p
		if p.updatedAt.After(step.playedAt) {
			step.playedAt = p.updatedAt
		}
	}
	if err := rows.Err(); err != nil {
		return step, fmt.Errorf("listing watch order progress: %w", err)
	}
	anchor := -1
	for i, id := range ids {
		if p := seen[id]; p.completed && (anchor < 0 || !p.updatedAt.Before(step.anchoredAt)) {
			anchor, step.anchoredAt = i, p.updatedAt
		}
	}
	if anchor < 0 {
		return step, nil
	}
	for i := anchor + 1; i < len(items); i++ {
		if p := seen[ids[i]]; !p.completed {
			step.next, step.progress = &items[i], p
			break
		}
	}
	return step, nil
}

// watchOrderDismissed reports whether the profile dismissed next from Next Up.
// A movie's dismissal ends once the order is played after it, as a dropped
// series' does.
func watchOrderDismissed(q NextUpQuery, next WatchOrderItem, playedAt time.Time) bool {
	if at, ok := q.DismissedMovies[next.ContentID]; ok {
		return !playedAt.Truncate(time.Second).After(at)
	}
	return slices.Contains(q.ExcludeEpisodeIDs, next.ContentID)
}

// visibleTitles returns those of ids the viewer may see.
func (r *NextUpRepository) visibleTitles(ctx context.Context, ids []string, access AccessFilter) ([]string, error) {
	args := []any{ids}
	conditions := []string{"mi.content_id = ANY($1::text[])"}
	argIdx := 2
	ApplyLibraryAccessFilter("mi.content_id", access, &conditions, &args, &argIdx)
	ApplySectionAccessFilter("mi", access, &conditions, &args, &argIdx)
	rows, err := r.pool.Query(ctx, `SELECT mi.content_id FROM media_items mi WHERE `+strings.Join(conditions, " AND "), args...)
	if err != nil {
		return nil, fmt.Errorf("checking watch order titles: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// mergeNextUp places watch order rows among the series rows by activity.
func mergeNextUp(series, ordered []NextUpResult, limit int) []NextUpResult {
	merged := make([]NextUpResult, 0, len(series)+len(ordered))
	for len(series) > 0 && len(ordered) > 0 {
		if ordered[0].ActivityAt.After(series[0].ActivityAt) {
			merged, ordered = append(merged, ordered[0]), ordered[1:]
		} else {
			merged, series = append(merged, series[0]), series[1:]
		}
	}
	merged = append(append(merged, series...), ordered...)
	return merged[:min(len(merged), limit)]
}
