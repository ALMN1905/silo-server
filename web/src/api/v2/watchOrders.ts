import type { components } from "./schema";
import { v2 } from "./request";

export type WatchOrderRun = components["schemas"]["CollectionWatchOrderRun"];
export type WatchOrderItem = components["schemas"]["CollectionWatchOrderItem"];
export type WatchOrderEntry = components["schemas"]["CollectionWatchOrderEntry"];

/** A server collection's watch order as the acting profile can play it. */
export async function getWatchOrderRun(
  collectionId: string,
  signal?: AbortSignal,
): Promise<WatchOrderRun> {
  return v2("GET /api/v2/collections/server/{id}/watch-order", {
    path: { id: collectionId },
    signal,
  });
}

/** The followed watch order that playback of an item goes on in, if any. */
export async function getCurrentWatchOrder(
  contentId: string,
  signal?: AbortSignal,
): Promise<string | undefined> {
  const current = await v2("GET /api/v2/watch-orders/current", {
    query: { content_id: contentId },
    signal,
  });
  return current.collection_id;
}

/** Stops following the orders that took over the show of an episode. */
export async function leaveWatchOrder(contentId: string): Promise<void> {
  await v2("DELETE /api/v2/watch-orders/current", { query: { content_id: contentId } });
}

export async function followWatchOrder(collectionId: string): Promise<void> {
  await v2("PUT /api/v2/collections/server/{id}/watch-order/follow", {
    path: { id: collectionId },
  });
}

export async function unfollowWatchOrder(collectionId: string): Promise<void> {
  await v2("DELETE /api/v2/collections/server/{id}/watch-order/follow", {
    path: { id: collectionId },
  });
}

export type AdminWatchOrder = components["schemas"]["AdminCollectionWatchOrder"];
export type WatchOrderTitle = components["schemas"]["CollectionWatchOrderTitle"];

export async function getAdminWatchOrder(
  collectionId: string,
  signal?: AbortSignal,
): Promise<AdminWatchOrder> {
  return v2("GET /api/v2/admin/collections/{id}/watch-order", {
    path: { id: collectionId },
    signal,
  });
}

export async function replaceAdminWatchOrder(
  collectionId: string,
  entries: WatchOrderEntry[],
): Promise<AdminWatchOrder> {
  return v2("PUT /api/v2/admin/collections/{id}/watch-order", {
    path: { id: collectionId },
    body: { entries },
  });
}
