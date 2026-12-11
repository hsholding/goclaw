import { useTranslation } from "react-i18next";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { useFbCustomer, type FbCustomer } from "./hooks/use-fb-customers";
import { FbLinkSection } from "./fb-customer-link";
import { CopyPhone, FbAdLine, FbGenderBadge, FbStatusBadge, splitLine, useFbTime, useGenderSource } from "./fb-customer-parts";

interface Props {
  pageId?: string;
  /** The row clicked; the dialog loads the full record (with the transcript). */
  row: FbCustomer | null;
  onOpenChange: (open: boolean) => void;
}

const BUBBLE: Record<string, string> = {
  customer: "bg-muted mr-8",
  bot: "bg-sky-500/10 ml-8",
  staff: "bg-emerald-500/10 ml-8",
  other: "bg-muted/50",
};

export function FbCustomerDialog({ pageId, row, onOpenChange }: Props) {
  const { t } = useTranslation("fb-customers");
  const fmt = useFbTime();
  const genderSource = useGenderSource();
  const { customer, loading, error } = useFbCustomer(pageId, row?.psid);
  // Customers only zProfile saw have no bot transcript: show what it sent.
  const lines = customer?.transcript?.length
    ? customer.transcript
    : [
        ...(customer?.z_messages ?? []).map((m) => `Khách: ${m}`),
        ...(customer?.z_page_last ? [`Nhân viên: ${customer.z_page_last}`] : []),
      ];
  const c = customer ?? row;

  return (
    <Dialog open={!!row} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl max-h-dvh sm:max-h-[85vh] flex flex-col overflow-y-auto overscroll-contain">
        {c && (
          <>
            <DialogHeader>
              <DialogTitle className="flex flex-wrap items-center gap-2 pr-8">
                {c.name || t("unknownName")}
                <FbStatusBadge status={c.status} />
              </DialogTitle>
              <DialogDescription>
                {t("detail.persona", { name: c.persona })} · {t(`source.${c.source}`, c.source)}
                {!c.ad?.name && c.ad_id ? ` · ${t("detail.ad", { id: c.ad_id })}` : ""}
              </DialogDescription>
              {c.ad?.name && <FbAdLine ad={c.ad} />}
            </DialogHeader>

            <dl className="grid grid-cols-1 sm:grid-cols-2 gap-x-6 gap-y-1.5 text-sm">
              <Field label={t("columns.callName")}>
                <span className="inline-flex items-center gap-1.5">
                  {c.call_name || "anh/chị"}
                  <FbGenderBadge gender={c.gender} />
                </span>
              </Field>
              <Field label={t("gender.label")}>
                <span className="text-muted-foreground">{genderSource(c)}</span>
              </Field>
              <Field label={t("columns.customerMsgs")}>
                <span className="tabular-nums">{c.customer_msgs ?? 0}</span>
              </Field>
              <Field label={t("columns.pageMsgs")}>
                <span className="tabular-nums">
                  {c.page_msgs ?? 0} ({t("pageMsgsSplitLong", { bot: c.bot_msgs ?? 0, staff: c.staff_msgs ?? 0 })})
                </span>
              </Field>
              <Field label={t("columns.phone")}>{c.phone ? <CopyPhone phone={c.phone} /> : "—"}</Field>
              <Field label={t("detail.reported")}>{c.phone ? (c.reported ? t("yes") : t("no")) : "—"}</Field>
              <Field label={t("columns.firstContact")}>{fmt(c.first_customer_at)}</Field>
              <Field label={t("columns.lastCustomer")}>{fmt(c.last_customer_at)}</Field>
              <Field label={t("columns.lastStaff")}>{fmt(c.last_human_at)}</Field>
              <Field label={t("detail.lastBot")}>{fmt(c.last_bot_at)}</Field>
              <Field label={t("columns.chases")}>
                {c.chases}
                {c.last_chase_at ? ` (${t("detail.lastChase", { at: fmt(c.last_chase_at) })})` : ""}
              </Field>
              <Field label={t("columns.nextChase")}>{fmt(c.next_chase_at)}</Field>
              <Field label={t("columns.inWindow")}>
                {c.in_window ? t("yes") : t("no")}
                {c.window_ends_at ? ` (${t("detail.windowEnds", { at: fmt(c.window_ends_at) })})` : ""}
              </Field>
              <Field label={t("detail.marketing")}>{c.marketing_opt_in ? t("yes") : t("no")}</Field>
              {c.answer_at && <Field label={t("detail.answerAt")}>{fmt(c.answer_at)}</Field>}
              <Field label="PSID"><span className="font-mono text-xs break-all">{c.psid}</span></Field>
            </dl>

            <FbLinkSection pageId={pageId} c={c} />

            <div className="flex min-h-[10rem] flex-1 flex-col">
              <h3 className="mb-2 text-sm font-medium">{t("detail.transcript")}</h3>
              <div className="min-h-0 flex-1 space-y-2 overflow-y-auto overscroll-contain rounded-md border p-3">
                {loading && !customer ? (
                  <p className="text-sm text-muted-foreground">{t("loading")}</p>
                ) : error ? (
                  <p className="text-sm text-destructive">{error instanceof Error ? error.message : String(error)}</p>
                ) : !lines.length ? (
                  <p className="text-sm text-muted-foreground">{t("detail.noTranscript")}</p>
                ) : (
                  lines.map((line, i) => {
                    const l = splitLine(line);
                    const comment = l.who === "customer" && l.label !== "Khách";
                    return (
                      <div key={i} className={cn("rounded-md px-3 py-2 text-sm", BUBBLE[l.who])}>
                        {l.label && (
                          <div className="mb-0.5 text-xs font-medium text-muted-foreground">
                            {l.who === "other" ? l.label : t(`speaker.${l.who}`)}
                            {comment ? ` ${t("speaker.viaComment")}` : ""}
                          </div>
                        )}
                        <div className="whitespace-pre-wrap break-words">{l.text}</div>
                      </div>
                    );
                  })
                )}
                {customer?.pending && (
                  <div className="rounded-md border border-dashed border-amber-500/50 px-3 py-2 text-sm">
                    <div className="mb-0.5 text-xs font-medium text-amber-700 dark:text-amber-400">{t("detail.pending")}</div>
                    <div className="whitespace-pre-wrap break-words">{customer.pending}</div>
                  </div>
                )}
              </div>
              <p className="mt-1 text-xs text-muted-foreground">{t("detail.transcriptNote")}</p>
            </div>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-dashed py-1 sm:block sm:border-0 sm:py-0">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-right sm:text-left">{children}</dd>
    </div>
  );
}
