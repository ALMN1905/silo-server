import { useEffect } from "react";
import { useT } from "@/i18n";
import type { ContinueWatchingItem } from "@/hooks/queries/progress";
import { useWatchDetail } from "@/hooks/queries/items";
import { useWatchOrderRun } from "@/hooks/queries/watchOrders";
import { nextInWatchOrder } from "@/lib/watchOrder";
import type { WatchRouteRequest } from "@/pages/watchRouteHelpers";
import { PlayingNextScreen } from "@/player/components/PlayingNextScreen";
import { recordAutoAdvance } from "@/player/stillWatching";
import type { EpisodeRef, PlaybackStartTrigger } from "@/player/types";
import { useWatchPlaybackController } from "./watchPlaybackContext";

interface WatchOrderPlayingNextProps {
  /** The playback that is ending, and the watch order it follows. */
  request: WatchRouteRequest;
  watchOrderId: string;
  seriesId?: string;
  continueWatchingItems: ContinueWatchingItem[];
  videoEnded: boolean;
  onPlayItem: (contentId: string) => void;
  onClose: () => void;
  /** The order cannot be read, so there is nothing to show over the video. */
  onUnavailable: () => void;
}

/**
 * The post-roll of a watch order: the order's next movie or episode, which
 * may belong to another show than the one ending. Loaded only when an ordered
 * item reaches its end, so none of it ships in the launch bundle.
 */
export default function WatchOrderPlayingNext({
  request,
  watchOrderId,
  seriesId,
  continueWatchingItems,
  videoEnded,
  onPlayItem,
  onClose,
  onUnavailable,
}: WatchOrderPlayingNextProps) {
  const controller = useWatchPlaybackController();
  const t = useT();
  const { data: run, isPending } = useWatchOrderRun(watchOrderId);
  const next = run && nextInWatchOrder(run.items, request.contentId);
  const { data: detail, isError: detailFailed } = useWatchDetail(next?.content_id);
  // Without the order there is no telling what follows: drop the post-roll
  // rather than claim the order is finished.
  const unreadable = !isPending && !run;
  useEffect(() => {
    if (unreadable) onUnavailable();
  }, [unreadable, onUnavailable]);

  // Until the order and the next item have been read there is nothing to
  // announce; "no next item" must not flash in the meantime.
  // A next item whose detail cannot be read is still offered, without artwork.
  if (!run || (next && !detail && !detailFailed)) return null;

  const nextRef: EpisodeRef | undefined = next
    ? {
        contentId: next.content_id,
        // A movie has no season or episode; the screen hides that line at zero.
        seasonNumber: next.season_number ?? 0,
        episodeNumber: next.episode_number ?? 0,
        title: next.title,
        runtime: 0,
        overview: detail?.overview,
        stillUrl: detail?.backdrop_url,
        stillThumbhash: detail?.backdrop_thumbhash,
        stillIsEpisodeStill: false,
        airDate: detail?.air_date ?? null,
        watchState: { played: next.watched },
        isMovie: next.type === "movie",
      }
    : undefined;

  const playNext = nextRef
    ? (trigger: PlaybackStartTrigger) => {
        if (trigger === "automatic") recordAutoAdvance();
        controller.startPlayback(
          {
            contentId: nextRef.contentId,
            watchOrderId,
            restart: next!.watched,
            returnHref: request.returnHref,
          },
          trigger,
        );
      }
    : undefined;

  return (
    <PlayingNextScreen
      seriesId={seriesId}
      seriesTitle={next ? (next.type === "episode" ? next.series_title : next.title) : run?.title}
      nextEpisode={nextRef}
      continueWatchingItems={continueWatchingItems}
      videoEnded={videoEnded}
      onPlayNow={playNext}
      onPlayItem={onPlayItem}
      onClose={onClose}
      endMessage={t("web.collections.watchOrder.finished")}
    />
  );
}
