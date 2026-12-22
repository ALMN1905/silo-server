package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Silo-Server/silo-server/internal/userstore/pgstore"
)

// A watch order interleaves seasons and movies, survives only for titles the
// collection still holds, and never plays a file that is not there.
func TestCollectionWatchOrderDB(t *testing.T) {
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

	f := seedWatchOrder(t, pool)
	prefix, collection, show, movie, outsider, episode := f.prefix, f.collection, f.show, f.movie, f.outsider, f.episode

	repo := NewLibraryCollectionRepository(pool)
	season := func(n int) *int { return &n }
	order := []WatchOrderEntry{
		{MediaItemID: show, SeasonNumber: season(1)},
		{MediaItemID: movie},
		{MediaItemID: show, EpisodeID: episode(0, 1)},
		{MediaItemID: show, SeasonNumber: season(2)},
	}

	for name, refused := range map[string][]WatchOrderEntry{
		"whole series":                 {{MediaItemID: show}},
		"episode inside listed season": {{MediaItemID: show, SeasonNumber: season(1)}, {MediaItemID: show, EpisodeID: episode(1, 2)}},
		"listed twice":                 {{MediaItemID: movie}, {MediaItemID: movie}},
		"missing season":               {{MediaItemID: show, SeasonNumber: season(7)}},
		"outside the libraries":        {{MediaItemID: outsider}},
	} {
		var refusal *WatchOrderError
		if err := repo.ReplaceWatchOrder(ctx, collection, refused); !errors.As(err, &refusal) {
			t.Errorf("%s: error = %v, want a refusal", name, err)
		}
	}

	if err := repo.ReplaceWatchOrder(ctx, collection, order); err != nil {
		t.Fatalf("replace watch order: %v", err)
	}
	expand := func(visible ...string) []string {
		t.Helper()
		items, err := repo.WatchOrderItems(ctx, collection, visible, AccessFilter{})
		if err != nil {
			t.Fatalf("expand watch order: %v", err)
		}
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.ContentID
		}
		return ids
	}
	want := []string{episode(1, 1), episode(1, 2), movie, episode(0, 1), episode(2, 1)}
	if got := expand(show, movie); !slices.Equal(got, want) {
		t.Fatalf("run = %v, want %v", got, want)
	}
	if got, want := expand(movie), []string{movie}; !slices.Equal(got, want) {
		t.Fatalf("run for a viewer without the series = %v, want %v", got, want)
	}

	// Play starts at the first item this profile has not finished.
	var userID int
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, prefix).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID) })
	profile := prefix + "-profile"
	exec(`INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'Watch order')`, profile, userID)
	for _, id := range []string{episode(1, 1), episode(1, 2)} {
		exec(`INSERT INTO user_watch_progress (user_id, profile_id, media_item_id, completed) VALUES ($1, $2, $3, TRUE)`, userID, profile, id)
	}
	resolver := NewCatalogResolver(NewBrowseRepository(pool), NewItemRepository(pool))
	run, err := NewWatchOrderRunner(resolver, repo, pgstore.NewPostgresProvider(pool)).Run(ctx, userID, profile, collection, AccessFilter{})
	if err != nil {
		t.Fatalf("run watch order: %v", err)
	}
	if len(run.Items) != len(want) || run.Items[run.StartIndex].ContentID != movie {
		t.Fatalf("run starts at %d of %+v, want the movie", run.StartIndex, run.Items)
	}

	// Removing a title from the collection removes its steps.
	exec(`DELETE FROM library_collection_items WHERE collection_id = $1 AND media_item_id = $2`, collection, movie)
	stored, err := repo.WatchOrder(ctx, collection)
	if err != nil {
		t.Fatalf("read watch order: %v", err)
	}
	if len(stored) != 3 {
		t.Fatalf("watch order after removing the movie = %+v, want the three series steps", stored)
	}
}

type watchOrderFixture struct {
	prefix, collection, show, movie, outsider string
	episode                                   func(season, number int) string
}

// seedWatchOrder stores a series with an OVA and two seasons, a movie in
// another library, and a manual collection spanning both.
func seedWatchOrder(t *testing.T, pool *pgxpool.Pool) watchOrderFixture {
	t.Helper()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	prefix := fmt.Sprintf("watch-order-%d", time.Now().UnixNano())
	var series, films, other int
	for name, id := range map[string]*int{"series": &series, "films": &films, "other": &other} {
		if err := pool.QueryRow(ctx, `INSERT INTO media_folders (type, name, enabled) VALUES ('mixed', $1, TRUE) RETURNING id`, prefix+name).Scan(id); err != nil {
			t.Fatalf("seed library: %v", err)
		}
	}
	show, movie, outsider, collection := prefix+"-show", prefix+"-movie", prefix+"-outsider", prefix+"-collection"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM library_collections WHERE id = $1`, collection)
		_, _ = pool.Exec(context.Background(), `DELETE FROM media_items WHERE content_id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(context.Background(), `DELETE FROM media_folders WHERE id = ANY($1)`, []int{series, films, other})
	})
	for _, title := range []struct {
		id, kind string
		library  int
	}{{show, "series", series}, {movie, "movie", films}, {outsider, "movie", other}} {
		exec(`INSERT INTO media_items (content_id, type, title) VALUES ($1, $2, $1)`, title.id, title.kind)
		exec(`INSERT INTO media_item_libraries (content_id, media_folder_id) VALUES ($1, $2)`, title.id, title.library)
	}
	exec(`INSERT INTO media_files (content_id, media_folder_id, file_path) VALUES ($1, $2, $3)`, movie, films, "/"+movie)
	episode := func(season, number int) string { return fmt.Sprintf("%s-s%de%d", prefix, season, number) }
	// Season 0 holds an OVA, season 2 has one episode without a file.
	for _, e := range []struct {
		season, number int
		file           bool
	}{{0, 1, true}, {1, 1, true}, {1, 2, true}, {2, 1, true}, {2, 2, false}} {
		id := episode(e.season, e.number)
		exec(`INSERT INTO episodes (content_id, series_id, season_number, episode_number, title) VALUES ($1, $2, $3, $4, $1)`, id, show, e.season, e.number)
		if e.file {
			exec(`INSERT INTO media_files (episode_id, media_folder_id, file_path) VALUES ($1, $2, $3)`, id, series, "/"+id)
		}
	}
	exec(`INSERT INTO library_collections (id, library_id, slug, title, collection_type) VALUES ($1, $2, $1, $1, 'manual')`, collection, series)
	exec(`INSERT INTO library_collection_libraries (collection_id, library_id) VALUES ($1, $2), ($1, $3)`, collection, series, films)

	return watchOrderFixture{prefix: prefix, collection: collection, show: show, movie: movie, outsider: outsider, episode: episode}
}
