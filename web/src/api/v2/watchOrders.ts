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

export async function getAdminWatchOrder(
  collectionId: string,
  signal?: AbortSignal,
): Promise<WatchOrderEntry[]> {
  const order = await v2("GET /api/v2/admin/collections/{id}/watch-order", {
    path: { id: collectionId },
    signal,
  });
  return order.entries;
}

export async function replaceAdminWatchOrder(
  collectionId: string,
  entries: WatchOrderEntry[],
): Promise<WatchOrderEntry[]> {
  const order = await v2("PUT /api/v2/admin/collections/{id}/watch-order", {
    path: { id: collectionId },
    body: { entries },
  });
  return order.entries;
}
