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

// followedWatchOrder is an order a profile follows: the titles it names and
// whether the profile has finished any of it.
type followedWatchOrder struct {
	CollectionID string
	Titles       []string
	Started      bool
}

// followedWatchOrdersSQL lists them, newest follow first. It is all an order
// with nothing finished costs: only a started one is expanded.
const followedWatchOrdersSQL = `
	SELECT f.collection_id,
		ARRAY(SELECT DISTINCT w.media_item_id FROM library_collection_watch_order w
			JOIN library_collection_items i ON i.collection_id = w.collection_id AND i.media_item_id = w.media_item_id
			WHERE w.collection_id = f.collection_id),
		EXISTS (
			SELECT 1 FROM library_collection_watch_order w
			JOIN library_collection_items i ON i.collection_id = w.collection_id AND i.media_item_id = w.media_item_id
			LEFT JOIN episodes e ON e.series_id = w.media_item_id
				AND (e.content_id = w.episode_id OR e.season_number = w.season_number
					OR (w.continues AND e.season_number > w.season_number))
			JOIN user_watch_progress uwp ON uwp.user_id = f.user_id AND uwp.profile_id = f.profile_id
				AND uwp.media_item_id = COALESCE(e.content_id, w.media_item_id) AND uwp.completed
			WHERE w.collection_id = f.collection_id)
	FROM library_collection_watch_order_follows f
	WHERE f.user_id = $1 AND f.profile_id = $2
	ORDER BY f.followed_at DESC, f.collection_id`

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
	followed, err := r.pool.Query(ctx, followedWatchOrdersSQL, q.UserID, q.ProfileID)
	if err != nil {
		return nil, nil, fmt.Errorf("listing followed watch orders: %w", err)
	}
	orders, err := pgx.CollectRows(followed, pgx.RowToStructByPos[followedWatchOrder])
	if err != nil {
		return nil, nil, fmt.Errorf("listing followed watch orders: %w", err)
	}

	speaking, err := r.speakingOrders(ctx, q, orders)
	if err != nil {
		return nil, nil, err
	}
	collections := NewLibraryCollectionRepository(r.pool)
	for _, order := range speaking {
		if !order.Started {
			continue
		}
		id := order.CollectionID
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
		step, err := r.nextInWatchOrder(ctx, q, items)
		if err != nil {
			return nil, nil, err
		}
		next, anchoredAt := step.next, step.anchoredAt
		if next == nil {
			continue
		}
		for _, seriesID := range orderedShows(steps) {
			if !slices.Contains(covered, seriesID) {
				covered = append(covered, seriesID)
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

// speakingOrders picks, from the followed orders newest first, the ones that
// speak for their titles, which each returned order lists. An order the viewer
// may not open is left out, as is one sharing a title with a newer one.
func (r *NextUpRepository) speakingOrders(ctx context.Context, q NextUpQuery, orders []followedWatchOrder) ([]followedWatchOrder, error) {
	// Only a title the viewer can see is claimed: an order does not hide
	// another behind one it cannot play.
	var titles []string
	for _, order := range orders {
		titles = append(titles, order.Titles...)
	}
	if len(titles) == 0 {
		return nil, nil
	}
	seen, err := r.visibleTitles(ctx, titles, q.AccessFilter)
	if err != nil {
		return nil, err
	}

	collections := NewLibraryCollectionRepository(r.pool)
	claimed := map[string]bool{}
	var speaking []followedWatchOrder
	for _, order := range orders {
		collection, err := collections.GetByID(ctx, order.CollectionID)
		if errors.Is(err, ErrLibraryCollectionNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if collection.Visibility != LibraryCollectionVisibilityVisible || !CanAccessLibraryCollection(collection, q.AccessFilter) {
			continue
		}
		titles := slices.DeleteFunc(order.Titles, func(title string) bool { return !slices.Contains(seen, title) })
		// Of orders sharing a title, the newest followed speaks for it.
		if slices.ContainsFunc(titles, func(title string) bool { return claimed[title] }) {
			continue
		}
		for _, title := range titles {
			claimed[title] = true
		}
		order.Titles = titles
		speaking = append(speaking, order)
	}
	return speaking, nil
}

// playingOrder names the followed order that playback of contentID goes on in,
// or "" when none does: the order speaking for its title, as in Next Up, with
// something playable after it.
func (r *NextUpRepository) playingOrder(ctx context.Context, q NextUpQuery, contentID string) (string, error) {
	followed, err := r.pool.Query(ctx, followedWatchOrdersSQL, q.UserID, q.ProfileID)
	if err != nil {
		return "", fmt.Errorf("listing followed watch orders: %w", err)
	}
	orders, err := pgx.CollectRows(followed, pgx.RowToStructByPos[followedWatchOrder])
	if err != nil {
		return "", fmt.Errorf("listing followed watch orders: %w", err)
	}
	if len(orders) == 0 {
		return "", nil
	}
	title := contentID
	err = r.pool.QueryRow(ctx, `SELECT series_id FROM episodes WHERE content_id = $1`, contentID).Scan(&title)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("finding the series of a watch order item: %w", err)
	}
	speaking, err := r.speakingOrders(ctx, q, orders)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(speaking, func(order followedWatchOrder) bool { return slices.Contains(order.Titles, title) })
	if i < 0 {
		return "", nil
	}
	order := speaking[i]
	steps, err := loadWatchOrder(ctx, r.pool, order.CollectionID)
	if err != nil {
		return "", err
	}
	// A show that only lends the order one episode goes on as usual.
	if title != contentID && !slices.Contains(orderedShows(steps), title) {
		return "", nil
	}
	items, err := NewLibraryCollectionRepository(r.pool).WatchOrderItems(ctx, order.CollectionID, order.Titles, q.AccessFilter)
	if err != nil {
		return "", err
	}
	at := slices.IndexFunc(items, func(item WatchOrderItem) bool { return item.ContentID == contentID })
	if at < 0 || !slices.ContainsFunc(items[at+1:], func(item WatchOrderItem) bool { return item.Playable }) {
		return "", nil
	}
	return order.CollectionID, nil
}

// leaveOrders stops the profile following every order that speaks for the show
// of contentID, an episode or a series: its viewer started the show in its
// normal order. A movie has no order of its own to go back to, and a show an
// order only borrows one episode from was never taken over by it.
func (r *NextUpRepository) leaveOrders(ctx context.Context, userID int, profileID, contentID string) error {
	show := contentID
	err := r.pool.QueryRow(ctx, `SELECT series_id FROM episodes WHERE content_id = $1`, contentID).Scan(&show)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("finding the series to leave watch orders for: %w", err)
	}
	followed, err := r.pool.Query(ctx, followedWatchOrdersSQL, userID, profileID)
	if err != nil {
		return fmt.Errorf("listing followed watch orders: %w", err)
	}
	orders, err := pgx.CollectRows(followed, pgx.RowToStructByPos[followedWatchOrder])
	if err != nil {
		return fmt.Errorf("listing followed watch orders: %w", err)
	}
	var leave []string
	for _, order := range orders {
		if !slices.Contains(order.Titles, show) {
			continue
		}
		steps, err := loadWatchOrder(ctx, r.pool, order.CollectionID)
		if err != nil {
			return err
		}
		if slices.Contains(orderedShows(steps), show) {
			leave = append(leave, order.CollectionID)
		}
	}
	if len(leave) == 0 {
		return nil
	}
	_, err = r.pool.Exec(ctx, `
		DELETE FROM library_collection_watch_order_follows
		WHERE user_id = $1 AND profile_id = $2 AND collection_id = ANY($3::text[])`, userID, profileID, leave)
	if err != nil {
		return fmt.Errorf("leaving watch orders: %w", err)
	}
	return nil
}

// orderedShows lists the shows an order speaks for: those it lists a season of
// or several episodes of. A show it borrows one episode from, as a crossover
// does, keeps its own next episode.
func orderedShows(steps []WatchOrderEntry) []string {
	episodes := map[string]int{}
	var shows []string
	for _, step := range steps {
		if step.EpisodeID != "" {
			episodes[step.MediaItemID]++
		}
		if step.SeasonNumber != nil || episodes[step.MediaItemID] > 1 {
			shows = append(shows, step.MediaItemID)
		}
	}
	return shows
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
		if p := seen[ids[i]]; !p.completed && items[i].Playable {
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
	// A show that only lends an order one episode keeps its own next episode,
	// which can be the very one the order offers.
	series = slices.DeleteFunc(series, func(row NextUpResult) bool {
		return slices.ContainsFunc(ordered, func(o NextUpResult) bool { return o.ContentID == row.ContentID })
	})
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
