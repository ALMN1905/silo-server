import { describe, expect, it } from "vitest";
import type { WatchOrderItem } from "@/api/v2/watchOrders";
import { nextInWatchOrder, watchOrderSteps } from "./watchOrder";

function item(content_id: string, entry_index: number, watched = false): WatchOrderItem {
  return { content_id, entry_index, watched, title: content_id, type: "episode" };
}

describe("nextInWatchOrder", () => {
  const items = [item("s1e1", 0, true), item("movie", 1), item("s2e1", 2)];

  it("moves from a season to the movie that follows it", () => {
    expect(nextInWatchOrder(items, "s1e1")?.content_id).toBe("movie");
  });

  it("skips an item already watched", () => {
    const skipped = [item("a", 0), item("b", 1, true), item("c", 2)];
    expect(nextInWatchOrder(skipped, "a")?.content_id).toBe("c");
  });

  it("goes on in order when everything after is watched", () => {
    const rewatch = [item("a", 0, true), item("b", 1, true), item("c", 2, true)];
    expect(nextInWatchOrder(rewatch, "a")?.content_id).toBe("b");
  });

  it("ends after the last item and ignores an item outside the order", () => {
    expect(nextInWatchOrder(items, "s2e1")).toBeUndefined();
    expect(nextInWatchOrder(items, "other")).toBeUndefined();
  });
});

describe("watchOrderSteps", () => {
  it("groups the items of one step", () => {
    const steps = watchOrderSteps([item("a", 0), item("b", 0), item("m", 1)]);
    expect(steps.map((step) => step.items.length)).toEqual([2, 1]);
  });
});
