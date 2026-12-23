import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getCurrentWatchOrder, leaveWatchOrder } from "@/api/v2/watchOrders";
import { watchOrderKeys } from "./keys";

// The player and the item pages use these, which ship in the launch bundle, so
// this module takes no interface text.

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
