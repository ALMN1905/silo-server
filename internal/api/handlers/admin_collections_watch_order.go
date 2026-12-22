package handlers

import (
	"context"

	"github.com/Silo-Server/silo-server/internal/catalog"
)

// AdminCollectionWatchOrder returns a manual collection's watch order.
func (h *LibraryCollectionHandler) AdminCollectionWatchOrder(ctx context.Context, id string) ([]catalog.WatchOrderEntry, error) {
	return h.repo.WatchOrder(ctx, id)
}

// AdminCollectionWatchOrderTitles lists the titles the order can place.
func (h *LibraryCollectionHandler) AdminCollectionWatchOrderTitles(ctx context.Context, id string) ([]catalog.WatchOrderTitle, error) {
	return h.repo.WatchOrderTitles(ctx, id)
}

// ReplaceAdminCollectionWatchOrder stores a manual collection's complete watch
// order.
func (h *LibraryCollectionHandler) ReplaceAdminCollectionWatchOrder(ctx context.Context, id string, entries []catalog.WatchOrderEntry) error {
	if _, err := h.adminManualCollection(ctx, id); err != nil {
		return err
	}
	return h.repo.ReplaceWatchOrder(ctx, id, entries)
}
