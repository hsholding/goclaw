import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MessagesSquare, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { TooltipProvider } from "@/components/ui/tooltip";
import { PageHeader } from "@/components/shared/page-header";
import { EmptyState } from "@/components/shared/empty-state";
import { SearchInput } from "@/components/shared/search-input";
import { TableSkeleton } from "@/components/shared/loading-skeleton";
import { useMinLoading } from "@/hooks/use-min-loading";
import { useDeferredLoading } from "@/hooks/use-deferred-loading";
import { cn } from "@/lib/utils";
import { FB_GENDERS, FB_ORIGINS, FB_REPORT_STATES, FB_STATUSES, useFbCustomers, useFbSalesPages, type FbCustomer } from "./hooks/use-fb-customers";
import { CopyPhone, FbCallName, FbChatLink, FbPageMsgs, FbProfileLink, FbStatusBadge, useFbTime } from "./fb-customer-parts";
import { FbCustomerDialog } from "./fb-customer-dialog";

const TH = "px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground whitespace-nowrap";
const TD = "px-3 py-2.5 whitespace-nowrap";

export function FbCustomersPage() {
  const { t } = useTranslation("fb-customers");
  const { t: tc } = useTranslation("common");
  const fmt = useFbTime();

  const { pages, loading: pagesLoading } = useFbSalesPages();
  const [chosenPage, setChosenPage] = useState("");
  const pageId = chosenPage || pages[0]?.page_id;
  const [status, setStatus] = useState("");
  const [gender, setGender] = useState("");
  const [origin, setOrigin] = useState("");
  const [reported, setReported] = useState("");
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<FbCustomer | null>(null);

  const { customers, counts, partial, loading, fetching, error, refresh } = useFbCustomers({
    pageId,
    status: status || undefined,
    gender: gender || undefined,
    origin: origin || undefined,
    reported: reported || undefined,
    q: search.trim() || undefined,
  });
  const spinning = useMinLoading(fetching);
  const showSkeleton = useDeferredLoading((pagesLoading || loading) && customers.length === 0);

  const chips = ["", ...FB_STATUSES] as const;

  return (
    <div className="p-4 sm:p-6 pb-10">
      <PageHeader
        title={t("title")}
        description={t("description")}
        actions={
          <Button variant="outline" size="sm" onClick={refresh} disabled={spinning || !pageId} className="gap-1">
            <RefreshCw className={"h-3.5 w-3.5" + (spinning ? " animate-spin" : "")} /> {tc("refresh")}
          </Button>
        }
      />

      {!pagesLoading && pages.length === 0 ? (
        <div className="mt-6">
          <EmptyState icon={MessagesSquare} title={t("noPageTitle")} description={t("noPageDescription")} />
        </div>
      ) : (
        <>
          <div className="mt-4 flex flex-wrap items-center gap-2">
            {pages.length > 1 && (
              <Select value={pageId ?? ""} onValueChange={setChosenPage}>
                <SelectTrigger className="w-full sm:w-[220px] text-base md:text-sm">
                  <SelectValue placeholder={t("choosePage")} />
                </SelectTrigger>
                <SelectContent>
                  {pages.map((p) => (
                    <SelectItem key={p.page_id} value={p.page_id}>
                      {p.name || p.page_id}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            <SearchInput
              value={search}
              onChange={setSearch}
              placeholder={t("searchPlaceholder")}
              className="w-full sm:w-72"
            />
            <Select value={gender || "all"} onValueChange={(v) => setGender(v === "all" ? "" : v)}>
              <SelectTrigger className="w-full sm:w-[160px] text-base md:text-sm" aria-label={t("gender.label")}>
                <SelectValue placeholder={t("gender.label")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("gender.all")}</SelectItem>
                {FB_GENDERS.map((g) => (
                  <SelectItem key={g} value={g}>
                    {t(`gender.${g}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={origin || "all"} onValueChange={(v) => setOrigin(v === "all" ? "" : v)}>
              <SelectTrigger className="w-full sm:w-[180px] text-base md:text-sm" aria-label={t("origin.label")}>
                <SelectValue placeholder={t("origin.label")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("origin.all")}</SelectItem>
                {FB_ORIGINS.map((o) => (
                  <SelectItem key={o} value={o}>
                    {t(`origin.${o}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={reported || "all"} onValueChange={(v) => setReported(v === "all" ? "" : v)}>
              <SelectTrigger className="w-full sm:w-[200px] text-base md:text-sm" aria-label={t("reportState.label")}>
                <SelectValue placeholder={t("reportState.label")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t("reportState.all")}</SelectItem>
                {FB_REPORT_STATES.map((r) => (
                  <SelectItem key={r} value={r}>
                    {t(`reportState.${r}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="mt-3 flex flex-wrap gap-1.5" role="tablist" aria-label={t("columns.status")}>
            {chips.map((s) => {
              const active = status === s;
              const n = counts?.[s || "all"];
              return (
                <button
                  key={s || "all"}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setStatus(s)}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-colors",
                    active ? "border-primary bg-primary text-primary-foreground" : "hover:bg-accent",
                  )}
                >
                  {s ? t(`status.${s}`) : t("status.all")}
                  {n !== undefined && (
                    <span className={cn("tabular-nums", active ? "opacity-90" : "text-muted-foreground")}>{n}</span>
                  )}
                </button>
              );
            })}
          </div>

          {partial && <p className="mt-2 text-xs text-amber-600 dark:text-amber-400">{t("partial")}</p>}

          <div className="mt-3">
            {showSkeleton ? (
              <TableSkeleton rows={8} />
            ) : error ? (
              <p className="text-sm text-destructive">{error instanceof Error ? error.message : String(error)}</p>
            ) : customers.length === 0 ? (
              <EmptyState
                icon={MessagesSquare}
                title={status || gender || origin || reported || search ? t("noMatchTitle") : t("emptyTitle")}
                description={status || gender || origin || reported || search ? t("noMatchDescription") : t("emptyDescription")}
              />
            ) : (
              <TooltipProvider delayDuration={200}>
                <div className="overflow-x-auto rounded-md border">
                  <table className="w-full min-w-[600px] text-sm">
                    <thead>
                      <tr className="border-b bg-muted/50">
                        <th className={TH}>{t("columns.name")}</th>
                        <th className={TH}>{t("columns.callName")}</th>
                        <th className={TH}>{t("columns.status")}</th>
                        <th className={TH}>{t("columns.phone")}</th>
                        <th className={TH}>{t("columns.source")}</th>
                        <th className={TH}>{t("columns.reported")}</th>
                        <th className={TH}>{t("columns.persona")}</th>
                        <th className={cn(TH, "text-right")}>{t("columns.customerMsgs")}</th>
                        <th className={TH}>{t("columns.pageMsgs")}</th>
                        <th className={TH}>{t("columns.firstContact")}</th>
                        <th className={TH}>{t("columns.lastCustomer")}</th>
                        <th className={TH}>{t("columns.lastStaff")}</th>
                        <th className={cn(TH, "text-right")}>{t("columns.chases")}</th>
                        <th className={TH}>{t("columns.nextChase")}</th>
                        <th className={TH}>{t("columns.inWindow")}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {customers.map((c) => (
                        <tr
                          key={c.psid}
                          className="cursor-pointer border-b last:border-0 hover:bg-muted/40"
                          onClick={() => setSelected(c)}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" || e.key === " ") {
                              e.preventDefault();
                              setSelected(c);
                            }
                          }}
                          tabIndex={0}
                        >
                          <td className={cn(TD, "font-medium max-w-[220px]")}>
                            <div className="truncate">
                              {c.name || <span className="text-muted-foreground">{t("unknownName")}</span>}
                            </div>
                            <div className="flex flex-wrap gap-x-3">
                              <FbChatLink c={c} />
                              <FbProfileLink c={c} />
                            </div>
                          </td>
                          <td className={TD}><FbCallName c={c} /></td>
                          <td className={TD}><FbStatusBadge status={c.status} /></td>
                          <td className={TD}>
                            {c.phone ? <CopyPhone phone={c.phone} /> : <span className="text-muted-foreground">—</span>}
                            {c.phone_source && (
                              <div className="text-xs text-muted-foreground">
                                {c.phone_source}
                                {c.carrier && ` · ${c.carrier}`}
                              </div>
                            )}
                          </td>
                          <td className={TD}>
                            {t(`source.${c.source}`, c.source)}
                            {c.origin === "both" && (
                              <span className="ml-1 text-xs text-muted-foreground">+ zProfile</span>
                            )}
                            {c.ad?.name ? (
                              <div
                                className="max-w-[220px] truncate text-xs text-muted-foreground"
                                title={[c.ad.name, c.ad.ad_set, c.ad.campaign].filter(Boolean).join(" · ")}
                              >
                                {c.ad.name}
                                {c.ad.ad_set && ` · ${c.ad.ad_set}`}
                              </div>
                            ) : (
                              c.ad_id && <span className="ml-1 text-xs text-muted-foreground">#{c.ad_id}</span>
                            )}
                          </td>
                          <td className={TD}>
                            {c.report_state === "none" ? (
                              <span className="text-muted-foreground">{t("reportState.none")}</span>
                            ) : (
                              <>
                                <div>{t(`reportState.${c.report_state}`)}</div>
                                <div className="text-xs text-muted-foreground">
                                  {fmt(c.report_state === "phone" ? c.reported_at : c.link_reported_at)}
                                </div>
                              </>
                            )}
                          </td>
                          <td className={TD}>{c.persona}</td>
                          <td className={cn(TD, "text-right tabular-nums")}>{c.customer_msgs ?? 0}</td>
                          <td className={TD}><FbPageMsgs c={c} /></td>
                          <td className={cn(TD, "text-muted-foreground")}>{fmt(c.first_customer_at)}</td>
                          <td className={TD}>{fmt(c.last_customer_at)}</td>
                          <td className={cn(TD, "text-muted-foreground")}>{fmt(c.last_human_at)}</td>
                          <td className={cn(TD, "text-right tabular-nums")}>{c.chases}</td>
                          <td className={TD}>{fmt(c.next_chase_at)}</td>
                          <td className={TD}>
                            {c.in_window ? (
                              <span className="text-emerald-600 dark:text-emerald-400">{t("yes")}</span>
                            ) : (
                              <span className="text-muted-foreground">{t("no")}</span>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </TooltipProvider>
            )}
          </div>
        </>
      )}

      <FbCustomerDialog pageId={pageId} row={selected} onOpenChange={(open) => !open && setSelected(null)} />
    </div>
  );
}
