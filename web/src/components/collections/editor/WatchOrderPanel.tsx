import { useId, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Plus, X } from "lucide-react";
import { toast } from "sonner";
import type { WatchOrderEntry } from "@/api/v2/watchOrders";
import type { BrowseItem } from "@/api/types";
import { Button } from "@/components/ui/button";
import { catalogKeys, watchOrderKeys } from "@/hooks/queries/keys";
import { useSeasonEpisodes, useSeasons } from "@/hooks/queries/episodes";
import { useAdminWatchOrder, useReplaceAdminWatchOrder } from "@/hooks/queries/watchOrders";
import { useT } from "@/i18n";
import { createCatalogSearchState, fetchCatalogItems } from "@/hooks/queries/catalog";
import { fetchCatalogSeasonEpisodes, fetchCatalogSeriesSeasons } from "@/hooks/queries/catalogRead";
import { useReportUnsavedChanges } from "@/hooks/useUnsavedChanges";
import { formatEpisodeCode } from "@/lib/episodeCardLabels";
import { seasonDisplayName } from "@/lib/seasonLabels";

const FIELD =
  "border-input bg-background focus-visible:ring-ring/50 h-9 min-w-0 rounded-md border px-3 text-sm outline-none focus-visible:ring-[3px]";

function sameEntry(a: WatchOrderEntry, b: WatchOrderEntry) {
  return (
    a.content_id === b.content_id &&
    a.season_number === b.season_number &&
    a.episode_id === b.episode_id
  );
}

/**
 * The watch order of a saved server collection: an ordered list of movies,
 * seasons and episodes, saved on its own with Save order.
 */
export function WatchOrderPanel({ collectionId }: { collectionId: string }) {
  const t = useT();
  const stored = useAdminWatchOrder(collectionId, true);
  const save = useReplaceAdminWatchOrder(collectionId);
  // Null while the list is as saved.
  const [edited, setEdited] = useState<WatchOrderEntry[] | null>(null);
  const titles = useQuery({
    queryKey: watchOrderKeys.titles(collectionId),
    queryFn: ({ signal }) =>
      fetchCatalogItems(
        createCatalogSearchState("library_collection", {
          collection_id: collectionId,
          uses_source_order: true,
        }),
        // Every title: the order can hold any of them.
        { signal },
      ),
  });
  useReportUnsavedChanges(edited !== null);
  const heading = useRef<HTMLHeadingElement>(null);
  const byId = new Map((titles.data ?? []).map((item) => [item.content_id, item]));
  // A title removed from the collection leaves the list too; saving its step
  // would put it back.
  const entries = (edited ?? stored.data ?? []).filter(
    (entry) => !titles.data || byId.has(entry.content_id),
  );

  if (stored.isError) {
    return (
      <p role="alert" className="text-destructive text-sm">
        {t("web.collections.watchOrder.loadFailed")}
      </p>
    );
  }
  if (!stored.data || !titles.data) return null;

  const move = (index: number, by: number) => {
    const next = [...entries];
    const [entry] = next.splice(index, 1);
    next.splice(index + by, 0, entry!);
    setEdited(next);
  };
  const add = (added: WatchOrderEntry[]) => {
    const fresh = added.filter((entry) => !entries.some((held) => sameEntry(held, entry)));
    if (fresh.length === 0) toast.info(t("web.collections.watchOrder.alreadyListed"));
    else setEdited([...entries, ...fresh]);
  };

  return (
    <section
      aria-labelledby="watch-order-editor"
      className="surface-panel space-y-3 rounded-2xl border-0 p-4 sm:p-5"
    >
      <div>
        <h2 id="watch-order-editor" ref={heading} tabIndex={-1} className="text-lg font-semibold">
          {t("web.collections.watchOrder.title")}
        </h2>
        <p className="text-muted-foreground text-sm">
          {t("web.collections.watchOrder.editorHelp")}
        </p>
      </div>
      {entries.length === 0 ? (
        <p className="text-muted-foreground text-sm">{t("web.collections.watchOrder.empty")}</p>
      ) : (
        <ol className="divide-border/60 divide-y">
          {entries.map((entry, index) => (
            <EntryRow
              key={`${entry.content_id}:${entry.season_number ?? ""}:${entry.episode_id ?? ""}`}
              entry={entry}
              title={byId.get(entry.content_id)?.title ?? entry.content_id}
              first={index === 0}
              last={index === entries.length - 1}
              disabled={save.isPending}
              onUp={() => move(index, -1)}
              onDown={() => move(index, 1)}
              onRemove={() => {
                setEdited(entries.filter((_, i) => i !== index));
                heading.current?.focus();
              }}
            />
          ))}
        </ol>
      )}
      <AddStep titles={titles.data ?? []} disabled={save.isPending} onAdd={add} />
      {edited ? (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            disabled={save.isPending}
            onClick={() =>
              save.mutate(entries, {
                onSuccess: () => {
                  setEdited(null);
                  toast.success(t("web.collections.watchOrder.saved"));
                },
                onError: (error) =>
                  toast.error(
                    error instanceof Error && error.message
                      ? error.message
                      : t("web.collections.watchOrder.saveFailed"),
                  ),
              })
            }
          >
            {t("web.collections.watchOrder.save")}
          </Button>
          <Button variant="outline" disabled={save.isPending} onClick={() => setEdited(null)}>
            {t("web.collections.watchOrder.discard")}
          </Button>
          <span className="text-muted-foreground text-sm" role="status">
            {t("web.collections.watchOrder.unsaved")}
          </span>
        </div>
      ) : null}
    </section>
  );
}

function EntryRow({
  entry,
  title,
  first,
  last,
  disabled,
  onUp,
  onDown,
  onRemove,
}: {
  entry: WatchOrderEntry;
  title: string;
  first: boolean;
  last: boolean;
  disabled: boolean;
  onUp: () => void;
  onDown: () => void;
  onRemove: () => void;
}) {
  const t = useT();
  // An episode step names its episode; its season is found in the series' list.
  const episode = useEpisodeOfSeries(
    entry.episode_id ? entry.content_id : undefined,
    entry.episode_id,
  );
  let label = title;
  if (entry.season_number !== undefined) {
    label = t("web.collections.watchOrder.seriesLine", {
      series: title,
      part: seasonDisplayName(entry.season_number),
    });
  } else if (entry.episode_id) {
    label = t("web.collections.watchOrder.seriesLine", {
      series: title,
      part: episode
        ? t("web.collections.watchOrder.episodeLine", {
            code: formatEpisodeCode(episode.season_number, episode.episode_number),
            title: episode.title,
          })
        : entry.episode_id,
    });
  }
  return (
    <li className="flex items-center gap-2 py-1.5 text-sm">
      <span className="min-w-0 flex-1 truncate">{label}</span>
      <Button
        variant="ghost"
        size="icon"
        disabled={disabled}
        // Not `disabled`, which would drop keyboard focus at the top or bottom.
        aria-disabled={first}
        className="aria-disabled:opacity-40"
        aria-label={t("web.collections.watchOrder.moveUp", { title: label })}
        onClick={first ? undefined : onUp}
      >
        <ArrowUp aria-hidden />
      </Button>
      <Button
        variant="ghost"
        size="icon"
        disabled={disabled}
        aria-disabled={last}
        className="aria-disabled:opacity-40"
        aria-label={t("web.collections.watchOrder.moveDown", { title: label })}
        onClick={last ? undefined : onDown}
      >
        <ArrowDown aria-hidden />
      </Button>
      <Button
        variant="ghost"
        size="icon"
        disabled={disabled}
        aria-label={t("web.collections.watchOrder.remove", { title: label })}
        onClick={onRemove}
      >
        <X aria-hidden />
      </Button>
    </li>
  );
}

/** One episode of a series, looked up across its seasons. */
function useEpisodeOfSeries(seriesId: string | undefined, episodeId: string | undefined) {
  const queryClient = useQueryClient();
  const { data } = useQuery({
    queryKey: [...catalogKeys.all, "watchOrderEpisode", seriesId, episodeId],
    queryFn: async () => {
      const { seasons } = await queryClient.fetchQuery({
        queryKey: catalogKeys.seriesSeasons(seriesId!),
        queryFn: () => fetchCatalogSeriesSeasons(seriesId!),
        staleTime: 5 * 60 * 1000,
      });
      for (const season of seasons) {
        const { episodes } = await queryClient.fetchQuery({
          queryKey: catalogKeys.seasonEpisodes(seriesId!, season.season_number),
          queryFn: () => fetchCatalogSeasonEpisodes(seriesId!, season.season_number),
          staleTime: 5 * 60 * 1000,
        });
        const found = episodes.find((episode) => episode.content_id === episodeId);
        if (found) return found;
      }
      return null;
    },
    enabled: !!seriesId && !!episodeId,
    staleTime: 5 * 60 * 1000,
  });
  return data ?? undefined;
}

/** Picks a title of the collection and, for a series, which of it to add. */
function AddStep({
  titles,
  disabled,
  onAdd,
}: {
  titles: BrowseItem[];
  disabled: boolean;
  onAdd: (entries: WatchOrderEntry[]) => void;
}) {
  const t = useT();
  const titleId = useId();
  const [contentId, setContentId] = useState("");
  // "all" for every season, else the season number.
  const [season, setSeason] = useState("all");
  // "" for the whole season.
  const [episodeId, setEpisodeId] = useState("");
  const title = titles.find((item) => item.content_id === contentId);
  const isSeries = title?.type === "series";
  const seasonsRead = useSeasons(isSeries ? contentId : undefined);
  const seasons = seasonsRead.data?.seasons ?? [];
  const seasonNumber = season === "all" ? -1 : Number(season);
  const episodes =
    useSeasonEpisodes(isSeries && season !== "all" ? contentId : undefined, seasonNumber).data
      ?.episodes ?? [];

  const addStep = () => {
    if (!title) return;
    if (!isSeries) onAdd([{ content_id: contentId }]);
    else if (season === "all") {
      // Specials are not part of a whole series.
      const regular = seasons.filter((each) => each.season_number > 0);
      if (regular.length === 0) toast.info(t("web.collections.watchOrder.noSeasons"));
      else
        onAdd(
          regular.map((each) => ({ content_id: contentId, season_number: each.season_number })),
        );
    } else if (episodeId) onAdd([{ content_id: contentId, episode_id: episodeId }]);
    else onAdd([{ content_id: contentId, season_number: seasonNumber }]);
  };

  return (
    <div className="flex flex-wrap items-end gap-2">
      <label htmlFor={titleId} className="flex min-w-48 flex-1 flex-col gap-1 text-sm">
        {t("web.collections.watchOrder.chooseTitle")}
        <select
          id={titleId}
          className={FIELD}
          value={contentId}
          disabled={disabled}
          onChange={(event) => {
            setContentId(event.target.value);
            setSeason("all");
            setEpisodeId("");
          }}
        >
          <option value="">{t("web.collections.watchOrder.chooseTitlePlaceholder")}</option>
          {titles
            .filter((item) => item.type === "movie" || item.type === "series")
            .map((item) => (
              <option key={item.content_id} value={item.content_id}>
                {item.year
                  ? t("web.collections.watchOrder.titleWithYear", {
                      title: item.title,
                      year: String(item.year),
                    })
                  : item.title}
              </option>
            ))}
        </select>
      </label>
      {isSeries ? (
        <label className="flex flex-col gap-1 text-sm">
          {t("web.collections.watchOrder.season")}
          <select
            className={FIELD}
            value={season}
            disabled={disabled}
            onChange={(event) => {
              setSeason(event.target.value);
              setEpisodeId("");
            }}
          >
            <option value="all">{t("web.collections.watchOrder.everySeason")}</option>
            {seasons.map((each) => (
              <option key={each.season_number} value={each.season_number}>
                {seasonDisplayName(each.season_number)}
              </option>
            ))}
          </select>
        </label>
      ) : null}
      {isSeries && season !== "all" ? (
        <label className="flex min-w-40 flex-col gap-1 text-sm">
          {t("web.collections.watchOrder.episode")}
          <select
            className={FIELD}
            value={episodeId}
            disabled={disabled}
            onChange={(event) => setEpisodeId(event.target.value)}
          >
            <option value="">{t("web.collections.watchOrder.wholeSeason")}</option>
            {episodes.map((each) => (
              <option key={each.content_id} value={each.content_id}>
                {t("web.collections.watchOrder.episodeLine", {
                  code: formatEpisodeCode(each.season_number, each.episode_number),
                  title: each.title,
                })}
              </option>
            ))}
          </select>
        </label>
      ) : null}
      <Button
        variant="outline"
        disabled={disabled || !title || (isSeries && !seasonsRead.data)}
        onClick={addStep}
      >
        <Plus aria-hidden />
        {t("web.collections.watchOrder.add")}
      </Button>
    </div>
  );
}
