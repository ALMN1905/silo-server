import { describe, expect, it } from "vitest";

import { homeDismissalForCard } from "./homeDismissals";

describe("homeDismissalForCard", () => {
  it("removes a watch order's movie from Next Up, anchored to the movie itself", () => {
    expect(
      homeDismissalForCard({ content_id: "movie-1", type: "movie", item_source: "next_up" }),
    ).toEqual({ itemId: "movie-1", surface: "next_up", mediaType: "movie", seriesId: "movie-1" });
  });
});
