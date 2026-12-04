import { useTranslation } from "react-i18next";
import { Check, Copy } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { useClipboard } from "@/hooks/use-clipboard";
import { useUiStore } from "@/stores/use-ui-store";
import { resolveTimezone } from "@/lib/format";
import type { FbStatus } from "./hooks/use-fb-customers";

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
