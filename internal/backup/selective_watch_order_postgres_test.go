package backup

import (
	"testing"
)

// A collection that kept its titles but lost its watch order can be restored
// from a backup, which puts the order back.
func TestLostWatchOrderIsRestoredDB(t *testing.T) {
	f := newSelectiveFixture(t)
	ctx, pool := t.Context(), f.pool
	wirePageTargets(f, new(bool), &[]string{})
	s := seedPages(t, f)
	movie := "watch-order-restore-" + s.suffix
	dbExec(t, pool, `INSERT INTO media_items (content_id, type, title, sort_title, status, genres)
		VALUES ($1, 'movie', $1, $1, 'matched', '{}')`, movie)
	t.Cleanup(func() { dbExec(t, pool, `DELETE FROM media_items WHERE content_id = $1`, movie) })
	dbExec(t, pool, `INSERT INTO library_collection_items (collection_id, media_item_id, position) VALUES ($1, $2, 900)`, s.plain, movie)
	dbExec(t, pool, `INSERT INTO library_collection_watch_order (collection_id, position, media_item_id) VALUES ($1, 0, $2)`, s.plain, movie)
	source, err := backupUnderLock(t, f.svc, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	dbExec(t, pool, `DELETE FROM library_collection_watch_order WHERE collection_id = $1`, s.plain)

	id := collectionItemID(s.plain)
	preview, err := f.svc.Preview(ctx, source.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := previewItem(t, preview, SectionCollections, id); !got.Selectable {
		t.Fatalf("collection without its order = %+v", got)
	}
	report := f.restoreRequest(t, RestoreRequest{BackupID: source.ID, Digest: preview.Digest, Selection: map[string][]string{SectionCollections: {id}}})
	if got := reportItem(t, report, SectionCollections, id); got.Outcome != OutcomeRestored {
		t.Fatalf("restoring it = %+v", got)
	}
	var steps int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM library_collection_watch_order WHERE collection_id = $1 AND media_item_id = $2`, s.plain, movie).Scan(&steps); err != nil {
		t.Fatal(err)
	}
	if steps != 1 {
		t.Fatalf("watch order steps after the restore = %d, want 1", steps)
	}
}
