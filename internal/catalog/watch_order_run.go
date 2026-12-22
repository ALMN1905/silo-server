package catalog

import (
	"context"
	"fmt"
	"slices"

	"github.com/Silo-Server/silo-server/internal/userstore"
)

// WatchOrderRun is a collection's watch order as one profile can play it.
type WatchOrderRun struct {
	Title   string
	Items   []WatchOrderItem
	Watched []bool // parallel to Items
	// StartIndex is the first unwatched item, or 0 when all are watched.
	StartIndex int
	// Following reports that the profile follows this order.
	Following bool
}

// WatchOrderRunner plays server collections in their watch order.
type WatchOrderRunner struct {
	resolver *CatalogResolver
	repo     *LibraryCollectionRepository
	stores   userstore.UserStoreProvider
}

// NewWatchOrderRunner returns a runner reading collection visibility through
// resolver and each profile's watched state through stores.
func NewWatchOrderRunner(resolver *CatalogResolver, repo *LibraryCollectionRepository, stores userstore.UserStoreProvider) *WatchOrderRunner {
	return &WatchOrderRunner{resolver: resolver, repo: repo, stores: stores}
}

// Run expands collectionID's watch order for a profile. A collection the
// viewer cannot see answers ErrCatalogSourceNotFound; one without a watch
// order has no items.
func (r *WatchOrderRunner) Run(ctx context.Context, userID int, profileID, collectionID string, access AccessFilter) (WatchOrderRun, error) {
	title, members, err := r.resolver.CollectionMembers(ctx, CatalogSourceLibraryCollection, collectionID, access)
	if err != nil {
		return WatchOrderRun{}, err
	}
	visible := make([]string, 0, len(members))
	for _, member := range members {
		if member != nil {
			visible = append(visible, member.ContentID)
		}
	}
	items, err := r.repo.WatchOrderItems(ctx, collectionID, visible, access)
	if err != nil {
		return WatchOrderRun{}, err
	}
	items = slices.DeleteFunc(items, func(item WatchOrderItem) bool { return !item.Playable })
	run := WatchOrderRun{Title: title, Items: items, Watched: make([]bool, len(items))}
	err = r.repo.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM library_collection_watch_order_follows
		WHERE user_id = $1 AND profile_id = $2 AND collection_id = $3)`, userID, profileID, collectionID).Scan(&run.Following)
	if err != nil {
		return WatchOrderRun{}, fmt.Errorf("checking watch order follow: %w", err)
	}
	if len(items) == 0 {
		return run, nil
	}
	store, err := r.stores.ForUser(ctx, userID)
	if err != nil {
		return WatchOrderRun{}, fmt.Errorf("getting user store: %w", err)
	}
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ContentID
	}
	progress, err := store.ListProgressByMediaItems(ctx, profileID, ids)
	if err != nil {
		return WatchOrderRun{}, fmt.Errorf("listing watch order progress: %w", err)
	}
	start := -1
	for i, id := range ids {
		run.Watched[i] = progress[id].Completed
		if !run.Watched[i] && start < 0 {
			start = i
		}
	}
	run.StartIndex = max(start, 0)
	return run, nil
}

// Playing names the followed watch order that playback of a movie or episode
// goes on in, or "" when the usual next item applies.
func (r *WatchOrderRunner) Playing(ctx context.Context, userID int, profileID, contentID string, access AccessFilter) (string, error) {
	next := NextUpRepository{pool: r.repo.pool}
	return next.playingOrder(ctx, NextUpQuery{UserID: userID, ProfileID: profileID, AccessFilter: access}, contentID)
}

// Leave stops a profile following the orders that took over the show of an
// episode or series, which it has just started in its normal order.
func (r *WatchOrderRunner) Leave(ctx context.Context, userID int, profileID, contentID string) error {
	next := NextUpRepository{pool: r.repo.pool}
	return next.leaveOrders(ctx, userID, profileID, contentID)
}

// Follow records that a profile is following collectionID's watch order, which
// Next Up then uses. Following again makes it the newest.
func (r *WatchOrderRunner) Follow(ctx context.Context, userID int, profileID, collectionID string, access AccessFilter) error {
	if _, _, err := r.resolver.CollectionMembers(ctx, CatalogSourceLibraryCollection, collectionID, access); err != nil {
		return err
	}
	_, err := r.repo.pool.Exec(ctx, `
		INSERT INTO library_collection_watch_order_follows (user_id, profile_id, collection_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, profile_id, collection_id) DO UPDATE SET followed_at = now()`,
		userID, profileID, collectionID)
	if err != nil {
		return fmt.Errorf("following watch order: %w", err)
	}
	return nil
}

// Unfollow stops a profile following collectionID's watch order.
func (r *WatchOrderRunner) Unfollow(ctx context.Context, userID int, profileID, collectionID string) error {
	_, err := r.repo.pool.Exec(ctx, `
		DELETE FROM library_collection_watch_order_follows
		WHERE user_id = $1 AND profile_id = $2 AND collection_id = $3`, userID, profileID, collectionID)
	if err != nil {
		return fmt.Errorf("unfollowing watch order: %w", err)
	}
	return nil
}
