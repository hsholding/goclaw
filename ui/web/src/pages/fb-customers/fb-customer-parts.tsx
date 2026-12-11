import { useTranslation } from "react-i18next";
import { Check, Copy, ExternalLink } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { useClipboard } from "@/hooks/use-clipboard";
import { useUiStore } from "@/stores/use-ui-store";
import { resolveTimezone } from "@/lib/format";
import type { FbCustomer, FbStatus } from "./hooks/use-fb-customers";

const STATUS_VARIANT: Record<FbStatus, "success" | "info" | "warning" | "secondary" | "outline"> = {
  has_phone: "success",
  chasing: "info",
  waiting_staff: "warning",
  stopped: "secondary",
  out_of_window: "outline",
};

export function FbStatusBadge({ status }: { status: FbStatus }) {
  const { t } = useTranslation("fb-customers");
  return <Badge variant={STATUS_VARIANT[status] ?? "outline"}>{t(`status.${status}`)}</Badge>;
}

/** The gender filter key ("nam" / "nu" / "unknown") of a customer. */
export function genderKey(gender?: string): "nam" | "nu" | "unknown" {
  if (gender === "nam") return "nam";
  if (gender === "nữ") return "nu";
  return "unknown";
}

/** How the gender was learnt, in the user's language. */
export function useGenderSource() {
  const { t } = useTranslation("fb-customers");
  return (c: Pick<FbCustomer, "gender" | "gender_source">) => {
    if (genderKey(c.gender) === "unknown") return t("genderSource.unknown");
    return c.gender_source === "khách tự xưng" ? t("genderSource.self") : t("genderSource.name");
  };
}

/** A small gender badge: blue for male, pink for female, grey when unknown. */
export function FbGenderBadge({ gender }: { gender?: string }) {
  const { t } = useTranslation("fb-customers");
  const key = genderKey(gender);
  const tone =
    key === "nam"
      ? "border-sky-500/40 text-sky-700 dark:text-sky-300"
      : key === "nu"
        ? "border-pink-500/40 text-pink-700 dark:text-pink-300"
        : "text-muted-foreground";
  return (
    <Badge variant="outline" className={"px-1.5 py-0 text-[10px] font-normal " + tone}>
      {t(`gender.${key}`)}
    </Badge>
  );
}

/** "anh Tuấn" with a gender badge; hovering shows how the gender was learnt. */
export function FbCallName({ c }: { c: FbCustomer }) {
  const source = useGenderSource();
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span className="inline-flex items-center gap-1.5" aria-label={`${c.call_name} — ${source(c)}`}>
          <span>{c.call_name || "anh/chị"}</span>
          <FbGenderBadge gender={c.gender} />
        </span>
      </TooltipTrigger>
      <TooltipContent>{source(c)}</TooltipContent>
    </Tooltip>
  );
}

/**
 * "Mở chat": the direct Business Suite chat when the customer's real Facebook
 * ID is known, else the page inbox with a hint of the name to search for.
 * Must sit inside a TooltipProvider.
 */
export function FbChatLink({ c }: { c: FbCustomer }) {
  const { t } = useTranslation("fb-customers");
  const href = c.chat_url || c.inbox_url;
  if (!href) return null;
  const link = (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => e.stopPropagation()}
      className="inline-flex items-center gap-1 text-xs font-normal text-primary hover:underline"
    >
      <ExternalLink className="h-3 w-3" />
      {t("link.openChat")}
    </a>
  );
  if (c.chat_url) return link;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{link}</TooltipTrigger>
      <TooltipContent>{t("link.searchName", { name: c.name || t("unknownName") })}</TooltipContent>
    </Tooltip>
  );
}

/** The customer's own Facebook profile, when it is known. */
export function FbProfileLink({ c }: { c: FbCustomer }) {
  const { t } = useTranslation("fb-customers");
  if (!c.profile_url) return null;
  return (
    <a
      href={c.profile_url}
      target="_blank"
      rel="noopener noreferrer"
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => e.stopPropagation()}
      className="inline-flex items-center gap-1 text-xs font-normal text-primary hover:underline"
    >
      <ExternalLink className="h-3 w-3" />
      {t("link.openProfile")}
    </a>
  );
}

/** Page messages: "12 (bot 10 · NV 2)". */
export function FbPageMsgs({ c }: { c: FbCustomer }) {
  const { t } = useTranslation("fb-customers");
  const page = c.page_msgs ?? (c.bot_msgs ?? 0) + (c.staff_msgs ?? 0);
  return (
    <span className="tabular-nums">
      {page}
      {page > 0 && (
        <span className="ml-1 text-xs text-muted-foreground">
          ({t("pageMsgsSplit", { bot: c.bot_msgs ?? 0, staff: c.staff_msgs ?? 0 })})
        </span>
      )}
    </span>
  );
}

/** Short local date-time ("14:05 04/12") in the user's timezone; "—" when empty. */
export function useFbTime() {
  const tz = useUiStore((s) => s.timezone);
  return (iso?: string) => {
    if (!iso) return "—";
    const opts: Intl.DateTimeFormatOptions = {
      hour: "2-digit",
      minute: "2-digit",
      day: "2-digit",
      month: "2-digit",
      hour12: false,
    };
    if (tz) opts.timeZone = resolveTimezone(tz);
    const parts = new Intl.DateTimeFormat("en-GB", opts).formatToParts(new Date(iso));
    const get = (type: string) => parts.find((p) => p.type === type)?.value ?? "";
    return `${get("hour")}:${get("minute")} ${get("day")}/${get("month")}`;
  };
}

export function CopyPhone({ phone }: { phone: string }) {
  const { t } = useTranslation("fb-customers");
  const { copied, copy } = useClipboard();
  return (
    <span className="inline-flex items-center gap-1 whitespace-nowrap">
      <span className="font-mono">{phone}</span>
      <button
        type="button"
        className="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground"
        onClick={(e) => {
          e.stopPropagation();
          void copy(phone);
        }}
        title={t("copyPhone")}
        aria-label={t("copyPhone")}
      >
        {copied ? <Check className="h-3.5 w-3.5 text-emerald-600" /> : <Copy className="h-3.5 w-3.5" />}
      </button>
    </span>
  );
}

/** Splits a transcript line "Khách: …" into speaker and text. */
export function splitLine(line: string): { who: "customer" | "bot" | "staff" | "other"; label: string; text: string } {
  const i = line.indexOf(": ");
  if (i < 0) return { who: "other", label: "", text: line };
  const label = line.slice(0, i);
  const text = line.slice(i + 2);
  // "Khách" or "Khách (bình luận)" for a comment the page answered privately.
  if (label.startsWith("Khách")) return { who: "customer", label, text };
  switch (label) {
    case "Bot":
      return { who: "bot", label, text };
    case "Nhân viên":
      return { who: "staff", label, text };
    default:
      return { who: "other", label, text };
  }
}

/**
 * Which ad the customer came from, by name (ad · ad set · campaign), with a
 * link to watch it.
 */
export function FbAdLine({ ad }: { ad: NonNullable<FbCustomer["ad"]> }) {
  const { t } = useTranslation("fb-customers");
  return (
    <div className="text-sm text-muted-foreground">
      <span className="font-medium text-foreground">{t(ad.video ? "detail.adVideo" : "detail.adNamed")}:</span>{" "}
      {[ad.name, ad.ad_set, ad.campaign].filter(Boolean).join(" · ")}
      {ad.link && (
        <a
          href={ad.link}
          target="_blank"
          rel="noopener noreferrer"
          className="ml-2 inline-flex items-center gap-1 text-xs text-primary hover:underline"
        >
          <ExternalLink className="h-3 w-3" />
          {t(ad.video ? "detail.watchVideo" : "detail.watchAd")}
        </a>
      )}
    </div>
  );
}
