package sections

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Silo-Server/silo-server/internal/catalog"
	"github.com/Silo-Server/silo-server/internal/userstore"
	"github.com/Silo-Server/silo-server/internal/userstore/pgstore"
)

// Every other Next Up row is an episode, so a movie from a followed watch
// order must survive the fetch that turns rows into Home cards.
func TestWatchOrderMovieReachesNextUpDB(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	prefix := fmt.Sprintf("watch-order-home-%d", time.Now().UnixNano())
	var library, userID int
	if err := pool.QueryRow(ctx, `INSERT INTO media_folders (type, name, enabled) VALUES ('mixed', $1, TRUE) RETURNING id`, prefix).Scan(&library); err != nil {
		t.Fatalf("seed library: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, prefix).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	show, movie, episode, collection, profile := prefix+"-show", prefix+"-movie", prefix+"-e1", prefix+"-collection", prefix+"-profile"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM library_collections WHERE id = $1`, collection)
		_, _ = pool.Exec(context.Background(), `DELETE FROM media_items WHERE content_id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM media_folders WHERE id = $1`, library)
	})
	for id, kind := range map[string]string{show: "series", movie: "movie"} {
		exec(`INSERT INTO media_items (content_id, type, title) VALUES ($1, $2, $1)`, id, kind)
		exec(`INSERT INTO media_item_libraries (content_id, media_folder_id) VALUES ($1, $2)`, id, library)
	}
	exec(`INSERT INTO episodes (content_id, series_id, season_number, episode_number, title) VALUES ($1, $2, 1, 1, $1)`, episode, show)
	exec(`INSERT INTO media_files (episode_id, media_folder_id, file_path) VALUES ($1, $2, $3)`, episode, library, "/"+episode)
	exec(`INSERT INTO media_files (content_id, media_folder_id, file_path) VALUES ($1, $2, $3)`, movie, library, "/"+movie)
	exec(`INSERT INTO library_collections (id, library_id, slug, title, collection_type) VALUES ($1, $2, $1, $1, 'manual')`, collection, library)
	exec(`INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'Watch order')`, profile, userID)
	exec(`INSERT INTO library_collection_watch_order_follows (user_id, profile_id, collection_id) VALUES ($1, $2, $3)`, userID, profile, collection)
	exec(`INSERT INTO user_watch_progress (user_id, profile_id, media_item_id, completed) VALUES ($1, $2, $3, TRUE)`, userID, profile, episode)
	one := 1
	if err := catalog.NewLibraryCollectionRepository(pool).ReplaceWatchOrder(ctx, collection, []catalog.WatchOrderEntry{
		{MediaItemID: show, SeasonNumber: &one}, {MediaItemID: movie},
	}); err != nil {
		t.Fatalf("replace watch order: %v", err)
	}

	fetcher := NewFetcher(pool)
	fetcher.StoreProvider = pgstore.NewPostgresProvider(pool)
	fetcher.NextUpRepo = catalog.NewNextUpRepository(pool, fetcher.StoreProvider)
	items, meta, err := fetcher.FetchNextUpItems(ctx, userID, profile, nil, nil, catalog.AccessFilter{}, 10)
	if err != nil {
		t.Fatalf("fetch next up: %v", err)
	}
	if len(items) != 1 || items[0].ContentID != movie || meta[movie].ItemSource != "next_up" {
		t.Fatalf("next up = %+v (%+v), want the movie", items, meta)
	}

	// The movie card is dismissed with itself as the series anchor.
	store, err := fetcher.StoreProvider.ForUser(ctx, userID)
	if err != nil {
		t.Fatalf("user store: %v", err)
	}
	if err := store.UpsertHomeDismissal(ctx, userstore.HomeItemDismissal{
		ProfileID: profile, Surface: userstore.HomeSurfaceNextUp, MediaItemID: movie, SeriesID: &movie,
		DismissedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	items, _, err = fetcher.FetchNextUpItems(ctx, userID, profile, nil, nil, catalog.AccessFilter{}, 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("next up after dismissing the movie = %+v, %v", items, err)
	}
}
