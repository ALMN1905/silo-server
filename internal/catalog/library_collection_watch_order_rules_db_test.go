package catalog

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Silo-Server/silo-server/internal/userstore/pgstore"
)

// A season that was already downloaded when the order stopped short of it is
// not new, so it does not join the order; a backup of the order brings back
// the same steps.
func TestWatchOrderSkippedSeasonAndRestoreDB(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	f := seedWatchOrder(t, pool)
	repo := NewLibraryCollectionRepository(pool)
	first := 1
	order := []WatchOrderEntry{{MediaItemID: f.show, SeasonNumber: &first}, {MediaItemID: f.movie}}
	if err := repo.ReplaceWatchOrder(ctx, f.collection, order); err != nil {
		t.Fatalf("replace watch order: %v", err)
	}
	stored, err := repo.WatchOrder(ctx, f.collection)
	if err != nil || len(stored) != 2 {
		t.Fatalf("order = %+v (%v), want only the two listed steps", stored, err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM library_collection_watch_order WHERE collection_id = $1`, f.collection); err != nil {
		t.Fatalf("clear order: %v", err)
	}
	steps := []WatchOrderStoredStep{
		{MediaItemID: f.movie},
		{MediaItemID: f.outsider},
		{MediaItemID: f.show, EpisodeID: f.prefix + "-gone"},
		{MediaItemID: f.show, SeasonNumber: &first},
	}
	var restored int
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		restored, err = RestoreWatchOrderInTx(ctx, tx, f.collection, steps)
		return err
	})
	if err != nil || restored != 2 {
		t.Fatalf("restored %d steps (%v), want the movie and the season", restored, err)
	}
	stored, err = repo.WatchOrder(ctx, f.collection)
	if err != nil {
		t.Fatalf("read restored order: %v", err)
	}
	got := []string{stored[0].MediaItemID, stored[1].MediaItemID}
	if want := []string{f.movie, f.show}; !slices.Equal(got, want) {
		t.Fatalf("restored order = %v, want %v", got, want)
	}
}

// A show an order borrows a single episode from keeps its own Next Up.
func TestOrderedShows(t *testing.T) {
	season := 1
	got := orderedShows([]WatchOrderEntry{
		{MediaItemID: "listed", SeasonNumber: &season},
		{MediaItemID: "borrowed", EpisodeID: "b1"},
		{MediaItemID: "interleaved", EpisodeID: "i1"},
		{MediaItemID: "interleaved", EpisodeID: "i2"},
		{MediaItemID: "movie"},
	})
	if want := []string{"listed", "interleaved"}; !slices.Equal(got, want) {
		t.Fatalf("shows = %v, want %v", got, want)
	}
}

// A finished movie whose file is gone still anchors the order, so what follows
// it is offered.
func TestWatchOrderAnchorWithoutFileDB(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	f := seedWatchOrder(t, pool)
	first := 1
	repo := NewLibraryCollectionRepository(pool)
	if err := repo.ReplaceWatchOrder(ctx, f.collection,
		[]WatchOrderEntry{{MediaItemID: f.movie}, {MediaItemID: f.show, SeasonNumber: &first}}); err != nil {
		t.Fatalf("replace watch order: %v", err)
	}
	var userID int
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, f.prefix).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID) })
	profile := f.prefix + "-profile"
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'Watch order')`, []any{profile, userID}},
		{`INSERT INTO user_watch_progress (user_id, profile_id, media_item_id, completed) VALUES ($1, $2, $3, TRUE)`, []any{userID, profile, f.movie}},
		{`INSERT INTO library_collection_watch_order_follows (user_id, profile_id, collection_id) VALUES ($1, $2, $3)`, []any{userID, profile, f.collection}},
		{`UPDATE media_files SET missing_since = now() WHERE content_id = $1`, []any{f.movie}},
	} {
		if _, err := pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	rows, _, err := NewNextUpRepository(pool, pgstore.NewPostgresProvider(pool)).followedNextUp(ctx, NextUpQuery{UserID: userID, ProfileID: profile})
	if err != nil {
		t.Fatalf("followed next up: %v", err)
	}
	if len(rows) != 1 || rows[0].ContentID != f.episode(1, 1) {
		t.Fatalf("next up = %+v, want the first episode after the movie", rows)
	}
}

// An episode an order offers is not offered a second time by its show.
func TestMergeNextUpListsAnEpisodeOnce(t *testing.T) {
	got := mergeNextUp(
		[]NextUpResult{{ContentID: "shared"}, {ContentID: "other"}},
		[]NextUpResult{{ContentID: "shared"}}, 10)
	ids := make([]string, len(got))
	for i, row := range got {
		ids[i] = row.ContentID
	}
	if len(ids) != 2 || !slices.Contains(ids, "shared") || !slices.Contains(ids, "other") {
		t.Fatalf("next up = %v, want each episode once", ids)
	}
}

// Playback started outside an order goes on in the followed one, as long as the
// order has something after the item.
func TestWatchOrderPlayingDB(t *testing.T) {
	dsn := os.Getenv("SILO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SILO_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	f := seedWatchOrder(t, pool)
	first := 1
	if err := NewLibraryCollectionRepository(pool).ReplaceWatchOrder(ctx, f.collection,
		[]WatchOrderEntry{{MediaItemID: f.movie}, {MediaItemID: f.show, SeasonNumber: &first}}); err != nil {
		t.Fatalf("replace watch order: %v", err)
	}
	var userID int
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, f.prefix).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID) })
	profile := f.prefix + "-profile"
	if _, err := pool.Exec(ctx, `INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'Watch order')`, profile, userID); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	runner := NewWatchOrderRunner(nil, NewLibraryCollectionRepository(pool), nil)
	want := func(contentID, collectionID string) {
		t.Helper()
		got, err := runner.Playing(ctx, userID, profile, contentID, AccessFilter{})
		if err != nil || got != collectionID {
			t.Fatalf("playing %s = %q (%v), want %q", contentID, got, err, collectionID)
		}
	}
	want(f.movie, "")
	if _, err := pool.Exec(ctx, `INSERT INTO library_collection_watch_order_follows (user_id, profile_id, collection_id) VALUES ($1, $2, $3)`,
		userID, profile, f.collection); err != nil {
		t.Fatalf("follow: %v", err)
	}
	want(f.movie, f.collection)
	want(f.episode(1, 1), f.collection)
	// Nothing follows the last listed episode, and the OVA is not listed.
	want(f.episode(1, 2), "")
	want(f.episode(0, 1), "")

	// A movie has no other order to go back to; picking an episode of the
	// show, listed or not, leaves the order.
	if err := runner.Leave(ctx, userID, profile, f.movie); err != nil {
		t.Fatalf("leave for a movie: %v", err)
	}
	want(f.movie, f.collection)
	if err := runner.Leave(ctx, userID, profile, f.episode(2, 1)); err != nil {
		t.Fatalf("leave: %v", err)
	}
	want(f.movie, "")
}
