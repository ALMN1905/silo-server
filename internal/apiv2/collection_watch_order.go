package apiv2

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/Silo-Server/silo-server/internal/api/handlers"
	catalogsvc "github.com/Silo-Server/silo-server/internal/catalog"
)

// AdminCollectionWatchOrderService is the optional watch-order seam on
// AdminCollections.
type AdminCollectionWatchOrderService interface {
	AdminCollectionWatchOrder(context.Context, string) ([]catalogsvc.WatchOrderEntry, error)
	AdminCollectionWatchOrderTitles(context.Context, string) ([]catalogsvc.WatchOrderTitle, error)
	ReplaceAdminCollectionWatchOrder(context.Context, string, []catalogsvc.WatchOrderEntry) error
}

// CollectionWatchOrderAPI plays server collections in their watch order
// (*catalog.WatchOrderRunner).
type CollectionWatchOrderAPI interface {
	Run(ctx context.Context, userID int, profileID, collectionID string, access catalogsvc.AccessFilter) (catalogsvc.WatchOrderRun, error)
	Follow(ctx context.Context, userID int, profileID, collectionID string, access catalogsvc.AccessFilter) error
	Unfollow(ctx context.Context, userID int, profileID, collectionID string) error
	Playing(ctx context.Context, userID int, profileID, contentID string, access catalogsvc.AccessFilter) (string, error)
	Leave(ctx context.Context, userID int, profileID, contentID string) error
}

// CollectionWatchOrderEntry is one step of a watch order.
type CollectionWatchOrderEntry struct {
	ContentID    string `json:"content_id" minLength:"1" doc:"The movie or series content ID" example:"series-tvdb-81189"`
	SeasonNumber *int   `json:"season_number,omitempty" minimum:"0" doc:"For a series, the whole season that plays at this step; 0 is Specials"`
	EpisodeID    string `json:"episode_id,omitempty" doc:"For a series, the one episode that plays at this step. A series names either season_number or episode_id; a movie neither"`
}

// CollectionWatchOrder is a collection's complete watch order.
type CollectionWatchOrder struct {
	Entries []CollectionWatchOrderEntry `json:"entries" required:"true" maxItems:"500" doc:"Every step in the order to play. Empty, never null; an empty list means the collection has no watch order"`
}

// CollectionWatchOrderTitle is a movie or series of the collection.
type CollectionWatchOrderTitle struct {
	ContentID string `json:"content_id" doc:"The movie or series content ID"`
	Type      string `json:"type" doc:"movie or series; other types cannot be placed in a watch order" example:"series"`
	Title     string `json:"title"`
	Year      int    `json:"year,omitempty"`
}

// AdminCollectionWatchOrder is a watch order with the titles it can place.
type AdminCollectionWatchOrder struct {
	Entries []CollectionWatchOrderEntry `json:"entries" required:"true" maxItems:"500" doc:"Every step in the order to play. Empty, never null; an empty list means the collection has no watch order"`
	Titles  []CollectionWatchOrderTitle `json:"titles" doc:"Every title the collection holds, whatever the reading profile may watch. Empty, never null"`
}

// CollectionWatchOrderOutput carries a collection's watch order.
type CollectionWatchOrderOutput struct {
	Body AdminCollectionWatchOrder
}

// CollectionWatchOrderInput is the replaceAdminCollectionWatchOrder request.
type CollectionWatchOrderInput struct {
	ID   ID `path:"id"`
	Body CollectionWatchOrder
}

// CollectionWatchOrderItem is one movie or episode of a watch order.
type CollectionWatchOrderItem struct {
	ContentID     string `json:"content_id" doc:"The movie or episode content ID"`
	Type          string `json:"type" enum:"movie,episode"`
	Title         string `json:"title" doc:"The movie's or episode's title"`
	SeriesID      string `json:"series_id,omitempty" doc:"An episode's series; absent for a movie"`
	SeriesTitle   string `json:"series_title,omitempty" doc:"An episode's series title; absent for a movie"`
	SeasonNumber  *int   `json:"season_number,omitempty"`
	EpisodeNumber *int   `json:"episode_number,omitempty"`
	EntryIndex    int    `json:"entry_index" doc:"The position, from 0, of the watch order step this item belongs to. Items of one season share it"`
	Watched       bool   `json:"watched" doc:"The acting profile has finished this item"`
}

// CollectionWatchOrderRun is a watch order as the acting profile can play it.
type CollectionWatchOrderRun struct {
	Title      string                     `json:"title" doc:"The collection's name"`
	Items      []CollectionWatchOrderItem `json:"items" doc:"Every movie and episode to play, in order. Items without a playable file or outside the viewer's access are left out. Empty, never null"`
	StartIndex int                        `json:"start_index" doc:"Where to start playing: the first unwatched item, or 0 when all are watched"`
	Following  bool                       `json:"following" doc:"The acting profile follows this order, so Continue Watching and Next Up use it"`
}

// CollectionWatchOrderRunOutput carries a playable watch order.
type CollectionWatchOrderRunOutput struct {
	Body CollectionWatchOrderRun
}

// CurrentWatchOrderInput is the getCurrentWatchOrder request.
type CurrentWatchOrderInput struct {
	ContentID string `query:"content_id" required:"true" minLength:"1" doc:"The movie or episode being played"`
}

// LeaveWatchOrderInput is the leaveCurrentWatchOrder request.
type LeaveWatchOrderInput struct {
	ContentID string `query:"content_id" required:"true" minLength:"1" doc:"The episode or series started in its normal order"`
}

// CurrentWatchOrder names the watch order a playback goes on in.
type CurrentWatchOrder struct {
	CollectionID string `json:"collection_id,omitempty" doc:"The server collection whose followed watch order picks what plays after this item. Absent when the usual next item applies"`
}

// CurrentWatchOrderOutput carries the watch order of a playback.
type CurrentWatchOrderOutput struct {
	Body CurrentWatchOrder
}

func registerCollectionWatchOrder(reg *Registry) {
	Register(reg, withOrigins(Operation{
		Operation: humaOp(http.MethodGet, Prefix+"/watch-orders/current", "getCurrentWatchOrder", "collections",
			"The followed watch order that playback of a movie or episode goes on in, for playback started outside the order."),
		Class: ClassProfileScoped, ServiceBacked: true,
	}, grantedCollectionRead), reg.getCurrentWatchOrder)
	leave := Operation{
		Operation: humaOp(http.MethodDelete, Prefix+"/watch-orders/current", "leaveCurrentWatchOrder", "collections",
			"Stop following the watch orders that took over a show. Call it when the viewer picks an episode from the show's season list."),
		Class: ClassProfileScoped, ServiceBacked: true, DemoRestricted: true, RetrySafety: RetrySafetyNaturalIdempotent,
	}
	leave.DefaultStatus = http.StatusNoContent
	Register(reg, withOrigins(leave, grantedCollectionWrite), reg.leaveCurrentWatchOrder)

	Register(reg, manualMembershipOperation(http.MethodGet, "/admin/collections/{id}/watch-order", "getAdminCollectionWatchOrder",
		"Read a manual collection's watch order: movies, seasons and episodes in the order to play them.", false), reg.getAdminCollectionWatchOrder)
	replace := manualMembershipOperation(http.MethodPut, "/admin/collections/{id}/watch-order", "replaceAdminCollectionWatchOrder",
		"Replace a manual collection's watch order. Titles the collection does not hold yet are added to it.", false)
	replace.RetrySafety = RetrySafetyNaturalIdempotent
	Register(reg, replace, reg.replaceAdminCollectionWatchOrder)

	Register(reg, withOrigins(Operation{
		Operation: humaOp(http.MethodGet, Prefix+"/collections/server/{id}/watch-order", "getServerCollectionWatchOrder", "collections",
			"The movies and episodes of a server collection's watch order that the acting profile can play, in order."),
		Class: ClassProfileScoped, ServiceBacked: true,
	}, grantedCollectionRead), reg.getServerCollectionWatchOrder)

	follow := func(method, id, summary string) Operation {
		return Operation{
			Operation: humaOp(method, Prefix+"/collections/server/{id}/watch-order/follow", id, "collections", summary),
			Class:     ClassProfileScoped, ServiceBacked: true, DemoRestricted: true, RetrySafety: RetrySafetyNaturalIdempotent,
		}
	}
	start := follow(http.MethodPut, "followServerCollectionWatchOrder",
		"Follow a server collection's watch order: Continue Watching and Next Up use it for its titles. Call it when playing the order.")
	start.DefaultStatus = http.StatusNoContent
	Register(reg, withOrigins(start, grantedCollectionWrite), reg.followServerCollectionWatchOrder)
	stop := follow(http.MethodDelete, "unfollowServerCollectionWatchOrder", "Stop following a server collection's watch order.")
	stop.DefaultStatus = http.StatusNoContent
	Register(reg, withOrigins(stop, grantedCollectionWrite), reg.unfollowServerCollectionWatchOrder)
}

func (reg *Registry) getCurrentWatchOrder(ctx context.Context, in *CurrentWatchOrderInput) (*CurrentWatchOrderOutput, error) {
	if reg.deps.CollectionWatchOrders == nil {
		return nil, unavailable("server collections")
	}
	userID, profileID, p := viewerIdentity(ctx)
	if p != nil {
		return nil, p
	}
	collectionID, err := reg.deps.CollectionWatchOrders.Playing(ctx, userID, profileID, in.ContentID, handlers.AccessFilterFromContext(ctx, ""))
	if err != nil {
		return nil, serviceProblem(err)
	}
	return &CurrentWatchOrderOutput{Body: CurrentWatchOrder{CollectionID: collectionID}}, nil
}

func (reg *Registry) leaveCurrentWatchOrder(ctx context.Context, in *LeaveWatchOrderInput) (*struct{}, error) {
	if reg.deps.CollectionWatchOrders == nil {
		return nil, unavailable("server collections")
	}
	userID, profileID, p := viewerIdentity(ctx)
	if p != nil {
		return nil, p
	}
	if err := reg.deps.CollectionWatchOrders.Leave(ctx, userID, profileID, in.ContentID); err != nil {
		return nil, serviceProblem(err)
	}
	return nil, nil
}

func (reg *Registry) followServerCollectionWatchOrder(ctx context.Context, in *AdminCollectionIDInput) (*struct{}, error) {
	if reg.deps.CollectionWatchOrders == nil {
		return nil, unavailable("server collections")
	}
	userID, profileID, p := viewerIdentity(ctx)
	if p != nil {
		return nil, p
	}
	err := reg.deps.CollectionWatchOrders.Follow(ctx, userID, profileID, string(in.ID), handlers.AccessFilterFromContext(ctx, ""))
	if errors.Is(err, catalogsvc.ErrCatalogSourceNotFound) {
		return nil, NewProblem(TypeNotFound, "The collection does not exist.")
	}
	if err != nil {
		return nil, serviceProblem(err)
	}
	return nil, nil
}

func (reg *Registry) unfollowServerCollectionWatchOrder(ctx context.Context, in *AdminCollectionIDInput) (*struct{}, error) {
	if reg.deps.CollectionWatchOrders == nil {
		return nil, unavailable("server collections")
	}
	userID, profileID, p := viewerIdentity(ctx)
	if p != nil {
		return nil, p
	}
	if err := reg.deps.CollectionWatchOrders.Unfollow(ctx, userID, profileID, string(in.ID)); err != nil {
		return nil, serviceProblem(err)
	}
	return nil, nil
}

func (reg *Registry) adminCollectionWatchOrder() (AdminCollectionWatchOrderService, *Problem) {
	svc, ok := reg.deps.AdminCollections.(AdminCollectionWatchOrderService)
	if !ok {
		return nil, unavailable("admin collections")
	}
	return svc, nil
}

func (reg *Registry) getAdminCollectionWatchOrder(ctx context.Context, in *AdminCollectionIDInput) (*CollectionWatchOrderOutput, error) {
	svc, p := reg.adminCollectionWatchOrder()
	if p != nil {
		return nil, p
	}
	entries, err := svc.AdminCollectionWatchOrder(ctx, string(in.ID))
	if err != nil {
		return nil, adminCollectionError(err)
	}
	titles, err := svc.AdminCollectionWatchOrderTitles(ctx, string(in.ID))
	if err != nil {
		return nil, adminCollectionError(err)
	}
	out := &CollectionWatchOrderOutput{Body: AdminCollectionWatchOrder{
		Entries: make([]CollectionWatchOrderEntry, 0, len(entries)),
		Titles:  make([]CollectionWatchOrderTitle, 0, len(titles)),
	}}
	for _, title := range titles {
		out.Body.Titles = append(out.Body.Titles, CollectionWatchOrderTitle(title))
	}
	for _, entry := range entries {
		out.Body.Entries = append(out.Body.Entries, CollectionWatchOrderEntry{
			ContentID: entry.MediaItemID, SeasonNumber: entry.SeasonNumber, EpisodeID: entry.EpisodeID,
		})
	}
	return out, nil
}

func (reg *Registry) replaceAdminCollectionWatchOrder(ctx context.Context, in *CollectionWatchOrderInput) (*CollectionWatchOrderOutput, error) {
	svc, p := reg.adminCollectionWatchOrder()
	if p != nil {
		return nil, p
	}
	entries := make([]catalogsvc.WatchOrderEntry, len(in.Body.Entries))
	for i, entry := range in.Body.Entries {
		entries[i] = catalogsvc.WatchOrderEntry{MediaItemID: entry.ContentID, SeasonNumber: entry.SeasonNumber, EpisodeID: entry.EpisodeID}
	}
	if err := svc.ReplaceAdminCollectionWatchOrder(ctx, string(in.ID), entries); err != nil {
		if refused, ok := errors.AsType[*catalogsvc.WatchOrderError](err); ok {
			return nil, NewProblem(TypeValidationFailed, refused.Reason).WithErrors(ProblemError{
				Location: "body.entries[" + strconv.Itoa(refused.Index) + "]",
				Code:     "invalid_entry",
				Detail:   refused.Reason,
			})
		}
		return nil, adminCollectionError(err)
	}
	return reg.getAdminCollectionWatchOrder(ctx, &AdminCollectionIDInput{ID: in.ID})
}

func (reg *Registry) getServerCollectionWatchOrder(ctx context.Context, in *AdminCollectionIDInput) (*CollectionWatchOrderRunOutput, error) {
	if reg.deps.CollectionWatchOrders == nil {
		return nil, unavailable("server collections")
	}
	userID, profileID, p := viewerIdentity(ctx)
	if p != nil {
		return nil, p
	}
	run, err := reg.deps.CollectionWatchOrders.Run(ctx, userID, profileID, string(in.ID), handlers.AccessFilterFromContext(ctx, ""))
	if errors.Is(err, catalogsvc.ErrCatalogSourceNotFound) {
		return nil, NewProblem(TypeNotFound, "The collection does not exist.")
	}
	if err != nil {
		return nil, serviceProblem(err)
	}
	out := &CollectionWatchOrderRunOutput{Body: CollectionWatchOrderRun{
		Title: run.Title, StartIndex: run.StartIndex, Following: run.Following, Items: make([]CollectionWatchOrderItem, 0, len(run.Items)),
	}}
	for i, item := range run.Items {
		out.Body.Items = append(out.Body.Items, CollectionWatchOrderItem{
			ContentID: item.ContentID, Type: item.Type, Title: item.Title,
			SeriesID: item.SeriesID, SeriesTitle: item.SeriesTitle,
			SeasonNumber: item.SeasonNumber, EpisodeNumber: item.EpisodeNumber,
			EntryIndex: item.EntryIndex, Watched: run.Watched[i],
		})
	}
	return out, nil
}
