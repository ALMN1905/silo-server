import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  followWatchOrder,
  getAdminWatchOrder,
  getCurrentWatchOrder,
  getWatchOrderRun,
  leaveWatchOrder,
  replaceAdminWatchOrder,
  unfollowWatchOrder,
  type WatchOrderEntry,
  type WatchOrderRun,
} from "@/api/v2/watchOrders";
import { t } from "@/i18n";
import { useWatchPlaybackController } from "@/playback/watchPlaybackContext";
import { catalogKeys, watchOrderKeys } from "./keys";

/** A server collection's watch order for the acting profile. Empty when it has none. */
export function useWatchOrderRun(collectionId: string | undefined) {
  return useQuery({
    queryKey: watchOrderKeys.run(collectionId ?? ""),
    queryFn: ({ signal }) => getWatchOrderRun(collectionId!, signal),
    enabled: !!collectionId,
    // Watched marks change with every playback.
    staleTime: 0,
  });
}

/**
 * The followed watch order that playback of an item goes on in, if any.
 * `isPending` while the answer is still being read.
 */
export function useCurrentWatchOrder(contentId: string | undefined) {
  const { data, isLoading } = useQuery({
    queryKey: watchOrderKeys.current(contentId ?? ""),
    queryFn: async ({ signal }) => (await getCurrentWatchOrder(contentId!, signal)) ?? null,
    enabled: !!contentId,
    staleTime: 0,
  });
  return { orderId: data ?? undefined, isPending: isLoading };
}

/**
 * Called when the viewer picks an episode from its season list: the show plays
 * in its normal order from then on. Playback does not wait for the answer, and
 * a failure leaves the order followed.
 */
export function useLeaveWatchOrder() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: leaveWatchOrder,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: watchOrderKeys.all });
      void queryClient.invalidateQueries({ queryKey: ["sections"] });
    },
  }).mutate;
}

/** Follows or stops following a watch order, so Continue Watching and Next Up use it or not. */
export function useSetWatchOrderFollow(collectionId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (follow: boolean) =>
      follow ? followWatchOrder(collectionId) : unfollowWatchOrder(collectionId),
    onSuccess: (_data, follow) => {
      queryClient.setQueryData<WatchOrderRun>(
        watchOrderKeys.run(collectionId),
        (run) => run && { ...run, following: follow },
      );
      void queryClient.invalidateQueries({ queryKey: ["watchOrders", "current"] });
      // Home's rows come from the order now, or no longer do.
      void queryClient.invalidateQueries({ queryKey: ["sections"] });
    },
    onError: () => toast.error(t("web.collections.watchOrder.followFailed")),
  });
}

/**
 * Plays a watch order from one of its items: follows the order and starts that
 * item with the order attached, so the player moves on to the order's next item.
 */
export function usePlayWatchOrder(collectionId: string) {
  const controller = useWatchPlaybackController();
  const follow = useSetWatchOrderFollow(collectionId);
  return {
    isStarting: follow.isPending,
    play: (item: { content_id: string; watched: boolean }) =>
      follow.mutate(true, {
        // A refused follow (a demo account, a lost request) must not stop playback.
        onSettled: () =>
          controller.startPlayback(
            {
              contentId: item.content_id,
              watchOrderId: collectionId,
              // A finished item would otherwise resume at its very end.
              restart: item.watched,
              returnHref: `${window.location.pathname}${window.location.search}`,
            },
            "viewer",
          ),
      }),
  };
}

export function useAdminWatchOrder(collectionId: string, enabled: boolean) {
  return useQuery({
    queryKey: watchOrderKeys.entries(collectionId),
    queryFn: ({ signal }) => getAdminWatchOrder(collectionId, signal),
    enabled,
  });
}

export function useReplaceAdminWatchOrder(collectionId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (entries: WatchOrderEntry[]) => replaceAdminWatchOrder(collectionId, entries),
    onSuccess: (order) => {
      queryClient.setQueryData(watchOrderKeys.entries(collectionId), order);
      void queryClient.invalidateQueries({ queryKey: watchOrderKeys.run(collectionId) });
      // Saving an order adds the titles the collection did not hold.
      void queryClient.invalidateQueries({ queryKey: catalogKeys.all });
    },
  });
}
