import { useState } from "react";
import { Check, ChevronDown, ListOrdered, Play } from "lucide-react";
import type { WatchOrderItem, WatchOrderRun } from "@/api/v2/watchOrders";
import { Button } from "@/components/ui/button";
import {
  usePlayWatchOrder,
  useSetWatchOrderFollow,
  useWatchOrderRun,
} from "@/hooks/queries/watchOrders";
import { useT, type Translate } from "@/i18n";
import { formatEpisodeCode } from "@/lib/episodeCardLabels";
import { seasonDisplayName } from "@/lib/seasonLabels";
import { watchOrderSteps, type WatchOrderStep } from "@/lib/watchOrder";
import { cn } from "@/lib/utils";

/**
 * A server collection's watch order on its page: the movies, seasons and
 * episodes in the order to play them, with Play in order and Follow. Renders
 * nothing for a collection without an order.
 */
export function WatchOrderSection({ collectionId }: { collectionId: string }) {
  const { data: run } = useWatchOrderRun(collectionId);
  // A collection without an order, the usual case, mounts no player hooks.
  if (!run?.items?.length) return null;
  return <WatchOrder collectionId={collectionId} run={run} />;
}

function WatchOrder({ collectionId, run }: { collectionId: string; run: WatchOrderRun }) {
  const t = useT();
  const follow = useSetWatchOrderFollow(collectionId);
  const player = usePlayWatchOrder(collectionId);
  const steps = watchOrderSteps(run.items);
  const start = run.items[run.start_index] ?? run.items[0]!;

  return (
    <section
      aria-labelledby="watch-order-heading"
      className="surface-panel space-y-4 rounded-2xl border-0 p-4 sm:p-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <h2 id="watch-order-heading" className="flex items-center gap-2 text-lg font-semibold">
            <ListOrdered aria-hidden className="size-5" />
            {t("web.collections.watchOrder.title")}
          </h2>
          <p className="text-muted-foreground text-sm">
            {t("web.collections.watchOrder.followHint")}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={player.isStarting} onClick={() => player.play(start)}>
            <Play aria-hidden />
            {t("web.collections.watchOrder.play")}
          </Button>
          <Button
            variant="outline"
            disabled={follow.isPending}
            onClick={() => follow.mutate(!run.following)}
          >
            {run.following
              ? t("web.collections.watchOrder.unfollow")
              : t("web.collections.watchOrder.follow")}
          </Button>
        </div>
      </div>
      <ol className="divide-border/60 divide-y">
        {steps.map((step) => (
          <Step
            key={step.entryIndex}
            step={step}
            currentId={start.content_id}
            disabled={player.isStarting}
            onPlay={player.play}
          />
        ))}
      </ol>
    </section>
  );
}

function itemLabel(t: Translate, item: WatchOrderItem): string {
  if (item.type !== "episode") return item.title;
  return t("web.collections.watchOrder.episodeLine", {
    code: formatEpisodeCode(item.season_number ?? 0, item.episode_number ?? 0),
    title: item.title,
  });
}

/** One step: a movie or a single episode as a row, a season as a list that opens. */
function Step({
  step,
  currentId,
  disabled,
  onPlay,
}: {
  step: WatchOrderStep;
  currentId: string;
  disabled: boolean;
  onPlay: (item: WatchOrderItem) => void;
}) {
  const t = useT();
  const first = step.items[0]!;
  const holdsCurrent = step.items.some((item) => item.content_id === currentId);
  const [open, setOpen] = useState<boolean>();
  if (step.items.length === 1) {
    return (
      <li>
        <ItemRow
          item={first}
          label={
            first.type === "episode"
              ? t("web.collections.watchOrder.seriesLine", {
                  series: first.series_title ?? "",
                  part: itemLabel(t, first),
                })
              : first.title
          }
          current={first.content_id === currentId}
          disabled={disabled}
          onPlay={onPlay}
        />
      </li>
    );
  }
  const expanded = open ?? holdsCurrent;
  const watched = step.items.filter((item) => item.watched).length;
  return (
    <li className="py-1">
      <button
        type="button"
        aria-expanded={expanded}
        onClick={() => setOpen(!expanded)}
        className="focus-visible:ring-ring/50 flex w-full items-center justify-between gap-3 rounded-lg px-2 py-2 text-start outline-none focus-visible:ring-[3px]"
      >
        <span className="min-w-0 font-medium">
          {t("web.collections.watchOrder.seriesLine", {
            series: first.series_title ?? "",
            part: seasonDisplayName(first.season_number ?? 0),
          })}
        </span>
        <span className="text-muted-foreground flex shrink-0 items-center gap-2 text-sm">
          {t("web.collections.watchOrder.watchedCount", {
            watched,
            total: step.items.length,
          })}
          <ChevronDown aria-hidden className={cn("size-4", expanded && "rotate-180")} />
        </span>
      </button>
      {expanded ? (
        <ol className="ps-4">
          {step.items.map((item) => (
            <li key={item.content_id}>
              <ItemRow
                item={item}
                label={itemLabel(t, item)}
                current={item.content_id === currentId}
                disabled={disabled}
                onPlay={onPlay}
              />
            </li>
          ))}
        </ol>
      ) : null}
    </li>
  );
}

function ItemRow({
  item,
  label,
  current,
  disabled,
  onPlay,
}: {
  item: WatchOrderItem;
  label: string;
  current: boolean;
  disabled: boolean;
  onPlay: (item: WatchOrderItem) => void;
}) {
  const t = useT();
  return (
    <button
      type="button"
      disabled={disabled}
      aria-current={current ? "step" : undefined}
      aria-label={
        item.watched
          ? t("web.collections.watchOrder.playFromWatched", { title: label })
          : t("web.collections.watchOrder.playFrom", { title: label })
      }
      onClick={() => onPlay(item)}
      className={cn(
        "hover:bg-muted/50 focus-visible:ring-ring/50 flex w-full items-center gap-3 rounded-lg px-2 py-2 text-start text-sm outline-none focus-visible:ring-[3px]",
        current && "bg-muted/40 font-medium",
      )}
    >
      <Play aria-hidden className="text-muted-foreground size-3.5 shrink-0" />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {item.watched ? (
        <span className="text-muted-foreground flex shrink-0 items-center gap-1">
          <Check aria-hidden className="size-4" />
          <span className="sr-only sm:not-sr-only">{t("web.collections.watchOrder.watched")}</span>
        </span>
      ) : null}
    </button>
  );
}
