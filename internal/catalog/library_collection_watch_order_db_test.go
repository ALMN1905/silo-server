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
		ids := make([]string, 0, len(items))
		for _, item := range items {
			if item.Playable {
				ids = append(ids, item.ContentID)
			}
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

// Next Up follows the order the profile last played, offering a movie between
// seasons, and new seasons join the order on their own.
func TestWatchOrderNextUpDB(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	var userID int
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, f.prefix).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID) })
	profile := f.prefix + "-profile"
	exec(`INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'Watch order')`, profile, userID)
	finished := time.Now().Add(-time.Hour)
	finish := func(id string) {
		t.Helper()
		finished = finished.Add(time.Minute)
		exec(`INSERT INTO user_watch_progress (user_id, profile_id, media_item_id, completed, updated_at) VALUES ($1, $2, $3, TRUE, $4)`,
			userID, profile, id, finished)
	}

	repo := NewLibraryCollectionRepository(pool)
	season := func(n int) *int { return &n }
	if err := repo.ReplaceWatchOrder(ctx, f.collection, []WatchOrderEntry{
		{MediaItemID: f.show, SeasonNumber: season(1)}, {MediaItemID: f.movie}, {MediaItemID: f.show, SeasonNumber: season(2)},
	}); err != nil {
		t.Fatalf("replace watch order: %v", err)
	}
	release := seedReleaseOrder(t, pool, f)

	resolver := NewCatalogResolver(NewBrowseRepository(pool), NewItemRepository(pool))
	runner := NewWatchOrderRunner(resolver, repo, pgstore.NewPostgresProvider(pool))
	nextUp := NewNextUpRepository(pool, pgstore.NewPostgresProvider(pool))
	want := func(step, contentID string) {
		t.Helper()
		rows, err := nextUp.ListNextUp(ctx, NextUpQuery{UserID: userID, ProfileID: profile, Limit: 10, FollowWatchOrders: true})
		if err != nil {
			t.Fatalf("%s: next up: %v", step, err)
		}
		if len(rows) != 1 || rows[0].ContentID != contentID {
			t.Fatalf("%s: next up = %+v, want only %s", step, rows, contentID)
		}
	}
	follow := func(id string) {
		t.Helper()
		if err := runner.Follow(ctx, userID, profile, id, AccessFilter{}); err != nil {
			t.Fatalf("follow: %v", err)
		}
	}

	finish(f.episode(1, 1))
	finish(f.episode(1, 2))
	want("not following", f.episode(2, 1))
	follow(f.collection)
	want("following", f.movie)
	follow(release)
	want("followed the other order", f.episode(2, 1))
	follow(f.collection)
	want("followed the first again", f.movie)
	wantMovieDismissal(t, nextUp, NextUpQuery{UserID: userID, ProfileID: profile, Limit: 10, FollowWatchOrders: true}, f.movie, finished)
	wantFollowing(t, runner, userID, profile, f.collection, true)
	if err := runner.Unfollow(ctx, userID, profile, release); err != nil {
		t.Fatalf("unfollow: %v", err)
	}
	wantFollowing(t, runner, userID, profile, release, false)
	finish(f.movie)
	want("after the movie", f.episode(2, 1))

	// A season that arrives later joins the end of the order.
	exec(`INSERT INTO episodes (content_id, series_id, season_number, episode_number, title) VALUES ($1, $2, 3, 1, $1)`, f.episode(3, 1), f.show)
	exec(`INSERT INTO media_files (episode_id, media_folder_id, file_path)
		SELECT $1, media_folder_id, $1 FROM media_item_libraries WHERE content_id = $2`, f.episode(3, 1), f.show)
	steps, err := repo.WatchOrder(ctx, f.collection)
	if err != nil {
		t.Fatalf("read watch order: %v", err)
	}
	if len(steps) != 4 || steps[3].SeasonNumber == nil || *steps[3].SeasonNumber != 3 {
		t.Fatalf("watch order with a new season = %+v", steps)
	}
	finish(f.episode(2, 1))
	want("after the listed seasons", f.episode(3, 1))

	// One file holding two episodes is one item of the run.
	exec(`UPDATE media_files SET multi_episode_start = 1, multi_episode_end = 2 WHERE episode_id = $1`, f.episode(1, 1))
	exec(`DELETE FROM media_files WHERE episode_id = $1`, f.episode(1, 2))
	wantRun(t, runner, userID, profile, f.collection, []string{f.episode(1, 1), f.movie, f.episode(2, 1), f.episode(3, 1)})
}

// A dismissed movie leaves the row empty until the order is played again.
func wantMovieDismissal(t *testing.T, repo *NextUpRepository, q NextUpQuery, movie string, lastPlayed time.Time) {
	t.Helper()
	for _, step := range []struct {
		name string
		at   time.Time
		rows int
	}{{"just dismissed", time.Now(), 0}, {"played since", lastPlayed.Add(-time.Second), 1}} {
		q.ExcludeEpisodeIDs, q.DismissedMovies = []string{movie}, map[string]time.Time{movie: step.at}
		got, err := repo.ListNextUp(context.Background(), q)
		if err != nil || len(got) != step.rows {
			t.Fatalf("%s: next up = %+v, %v; want %d rows", step.name, got, err, step.rows)
		}
	}
}

func wantFollowing(t *testing.T, runner *WatchOrderRunner, userID int, profileID, collectionID string, following bool) {
	t.Helper()
	run, err := runner.Run(context.Background(), userID, profileID, collectionID, AccessFilter{})
	if err != nil || run.Following != following {
		t.Fatalf("following = %v, %v; want %v", run.Following, err, following)
	}
}

func wantRun(t *testing.T, runner *WatchOrderRunner, userID int, profileID, collectionID string, want []string) {
	t.Helper()
	run, err := runner.Run(context.Background(), userID, profileID, collectionID, AccessFilter{})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	ids := make([]string, len(run.Items))
	for i, item := range run.Items {
		ids[i] = item.ContentID
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("run = %v, want %v", ids, want)
	}
}

// seedReleaseOrder adds a second collection ordering the same show without the
// movie, and returns its ID.
func seedReleaseOrder(t *testing.T, pool *pgxpool.Pool, f watchOrderFixture) string {
	t.Helper()
	ctx := context.Background()
	release := f.collection + "-release"
	for _, statement := range []string{
		`INSERT INTO library_collections (id, library_id, slug, title, collection_type)
		 SELECT $1, library_id, $1, $1, 'manual' FROM library_collections WHERE id = $2`,
		`INSERT INTO library_collection_libraries (collection_id, library_id)
		 SELECT $1, library_id FROM library_collection_libraries WHERE collection_id = $2`,
	} {
		if _, err := pool.Exec(ctx, statement, release, f.collection); err != nil {
			t.Fatalf("seed release order: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM library_collections WHERE id = $1`, release)
	})
	one, two := 1, 2
	if err := NewLibraryCollectionRepository(pool).ReplaceWatchOrder(ctx, release, []WatchOrderEntry{
		{MediaItemID: f.show, SeasonNumber: &one}, {MediaItemID: f.show, SeasonNumber: &two},
	}); err != nil {
		t.Fatalf("replace release order: %v", err)
	}
	return release
}
