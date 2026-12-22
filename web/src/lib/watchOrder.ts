import type { WatchOrderItem } from "@/api/v2/watchOrders";

/**
 * What plays after `contentId` in a watch order: the first unwatched item
 * after it, or simply the next one when everything after it is watched.
 * Undefined at the end of the order or for an item the order does not hold.
 */
export function nextInWatchOrder(
  items: readonly WatchOrderItem[],
  contentId: string,
): WatchOrderItem | undefined {
  const index = items.findIndex((item) => item.content_id === contentId);
  if (index < 0) return undefined;
  const rest = items.slice(index + 1);
  return rest.find((item) => !item.watched) ?? rest[0];
}

export interface WatchOrderStep {
  entryIndex: number;
  items: WatchOrderItem[];
}

/** The order's items grouped by the step (a movie, a season or an episode) they come from. */
export function watchOrderSteps(items: readonly WatchOrderItem[]): WatchOrderStep[] {
  const steps: WatchOrderStep[] = [];
  for (const item of items) {
    const last = steps[steps.length - 1];
    if (last && last.entryIndex === item.entry_index) last.items.push(item);
    else steps.push({ entryIndex: item.entry_index, items: [item] });
  }
  return steps;
}
