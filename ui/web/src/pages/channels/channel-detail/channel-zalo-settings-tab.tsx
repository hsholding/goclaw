import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2, Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";
import type { ChannelInstanceData } from "@/types/channel";
import {
  DEFAULT_ZALO_DONE_REACTION,
  DEFAULT_ZALO_REACTION,
  ZALO_BASIC_REACTION_COUNT,
  ZALO_ZCA_REACTION_COUNT,
  zaloReactionOptions,
} from "../zalo/zalo-reactions";

// Defaults mirror the server (internal/channels/zalo/personal/features.go).
export const ZALO_RATE_LIMIT_DEFAULT_MAX = 20;
export const ZALO_RATE_LIMIT_DEFAULT_WINDOW = 30;
const RATE_LIMIT_MAX_CAP = 1000;
const RATE_LIMIT_WINDOW_CAP = 3600;

export interface ZaloSettingsValues {
  rateLimitEnabled: boolean;
  rateLimitMax: number;
  rateLimitWindow: number;
  reactionEnabled: boolean;
  reactionEmoji: string;
  /** What happens to the reaction once the reply is sent. */
  reactionDoneMode: "remove" | "change";
  reactionDoneEmoji: string;
  quoteReply: "group" | "all" | "off";
  sendSeen: boolean;
  textStyle: boolean;
  identitySync: boolean;
}

function toPositiveInt(value: unknown, fallback: number): number {
  const n = typeof value === "number" ? value : Number(value);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : fallback;
}

/** Reads the Zalo Personal settings out of an instance config, applying server defaults. */
export function readZaloSettings(config: Record<string, unknown> | null | undefined): ZaloSettingsValues {
  const c = config ?? {};
  const emoji = typeof c.reaction_emoji === "string" ? c.reaction_emoji : "";
  const quote = c.quote_reply;
  return {
    rateLimitEnabled: c.rate_limit_enabled !== false,
    rateLimitMax: toPositiveInt(c.rate_limit_max, ZALO_RATE_LIMIT_DEFAULT_MAX),
    rateLimitWindow: toPositiveInt(c.rate_limit_window_seconds, ZALO_RATE_LIMIT_DEFAULT_WINDOW),
    reactionEnabled: c.reaction_level === "full",
    reactionEmoji: zaloReactionOptions.some((o) => o.value === emoji) ? emoji : DEFAULT_ZALO_REACTION,
    reactionDoneMode: c.reaction_done_mode === "change" ? "change" : "remove",
    reactionDoneEmoji: zaloReactionOptions.some((o) => o.value === c.reaction_done_emoji)
      ? (c.reaction_done_emoji as string)
      : DEFAULT_ZALO_DONE_REACTION,
    quoteReply: quote === "all" || quote === "off" ? quote : "group",
    sendSeen: c.send_seen !== false,
    textStyle: c.text_style !== false,
    identitySync: c.identity_sync !== false,
  };
}

/** Merges the settings back into a config object, leaving every other key untouched. */
export function applyZaloSettings(
  config: Record<string, unknown> | null | undefined,
  v: ZaloSettingsValues,
): Record<string, unknown> {
  return {
    ...(config ?? {}),
    rate_limit_enabled: v.rateLimitEnabled,
    rate_limit_max: Math.min(toPositiveInt(v.rateLimitMax, ZALO_RATE_LIMIT_DEFAULT_MAX), RATE_LIMIT_MAX_CAP),
    rate_limit_window_seconds: Math.min(
      toPositiveInt(v.rateLimitWindow, ZALO_RATE_LIMIT_DEFAULT_WINDOW),
      RATE_LIMIT_WINDOW_CAP,
    ),
    reaction_level: v.reactionEnabled ? "full" : "off",
    reaction_emoji: v.reactionEmoji,
    reaction_done_mode: v.reactionDoneMode,
    reaction_done_emoji: v.reactionDoneEmoji,
    quote_reply: v.quoteReply,
    send_seen: v.sendSeen,
    text_style: v.textStyle,
    identity_sync: v.identitySync,
  };
}

interface ChannelZaloSettingsTabProps {
  instance: ChannelInstanceData;
  onUpdate: (updates: Record<string, unknown>) => Promise<void>;
}

function SettingRow({
  id,
  title,
  description,
  checked,
  onCheckedChange,
}: {
  id: string;
  title: string;
  description: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <div className="flex items-start justify-between gap-4">
      <div className="min-w-0 space-y-1">
        <Label htmlFor={id} className="text-sm font-medium">{title}</Label>
        <p className="text-sm text-muted-foreground">{description}</p>
      </div>
      <Switch id={id} checked={checked} onCheckedChange={onCheckedChange} className="mt-0.5" />
    </div>
  );
}

export function ChannelZaloSettingsTab({ instance, onUpdate }: ChannelZaloSettingsTabProps) {
  const { t } = useTranslation("channels");
  const config = useMemo(
    () => (instance.config ?? {}) as Record<string, unknown>,
    [instance.config],
  );
  const initial = useMemo(() => readZaloSettings(config), [config]);
  const [values, setValues] = useState<ZaloSettingsValues>(initial);
  const [saving, setSaving] = useState(false);

  useEffect(() => { setValues(initial); }, [initial]);

  const set = <K extends keyof ZaloSettingsValues>(key: K, value: ZaloSettingsValues[K]) =>
    setValues((prev) => ({ ...prev, [key]: value }));

  const dirty = JSON.stringify(values) !== JSON.stringify(initial);
  const selected = zaloReactionOptions.find((o) => o.value === values.reactionEmoji);
  const selectedDone = zaloReactionOptions.find((o) => o.value === values.reactionDoneEmoji);
  const doneChange = values.reactionDoneMode === "change";
  const basic = zaloReactionOptions.slice(0, ZALO_BASIC_REACTION_COUNT);
  const extended = zaloReactionOptions.slice(ZALO_BASIC_REACTION_COUNT);

  const handleSave = async () => {
    setSaving(true);
    try {
      await onUpdate({ config: applyZaloSettings(config, values) });
    } catch { // toast shown by hook
    } finally {
      setSaving(false);
    }
  };

  const emojiGrid = (
    options: typeof zaloReactionOptions,
    current: string,
    onPick: (value: string) => void,
    disabled: boolean,
  ) => (
    <div className="flex flex-wrap gap-1">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          title={`${o.name} (${o.value})`}
          aria-label={o.name}
          aria-pressed={current === o.value}
          disabled={disabled}
          onClick={() => onPick(o.value)}
          className={cn(
            "flex h-10 w-10 items-center justify-center rounded-md border text-xl transition-colors",
            "hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
            "disabled:cursor-not-allowed disabled:opacity-50",
            current === o.value ? "border-primary bg-primary/10" : "border-transparent",
          )}
        >
          <span aria-hidden>{o.glyph}</span>
        </button>
      ))}
    </div>
  );
  const pickWorking = (value: string) => set("reactionEmoji", value);
  const pickDone = (value: string) => set("reactionDoneEmoji", value);

  return (
    <div className="space-y-8">
      {/* Send rate limit */}
      <section className="space-y-4">
        <SettingRow
          id="zalo-rate-limit"
          title={t("detail.zalo.rateLimit.title", { defaultValue: "Send rate limit" })}
          description={t("detail.zalo.rateLimit.description", {
            defaultValue:
              "Pace outgoing messages so a burst does not trip Zalo's \"sent too fast\" error (127), which means the message was not delivered. When the limit is reached, further messages wait instead of failing.",
          })}
          checked={values.rateLimitEnabled}
          onCheckedChange={(v) => set("rateLimitEnabled", v)}
        />
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="zalo-rate-max">
              {t("detail.zalo.rateLimit.max", { defaultValue: "Maximum sends" })}
            </Label>
            <Input
              id="zalo-rate-max"
              type="number"
              inputMode="numeric"
              min={1}
              max={RATE_LIMIT_MAX_CAP}
              disabled={!values.rateLimitEnabled}
              value={values.rateLimitMax}
              onChange={(e) => set("rateLimitMax", Number(e.target.value))}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="zalo-rate-window">
              {t("detail.zalo.rateLimit.window", { defaultValue: "Per window (seconds)" })}
            </Label>
            <Input
              id="zalo-rate-window"
              type="number"
              inputMode="numeric"
              min={1}
              max={RATE_LIMIT_WINDOW_CAP}
              disabled={!values.rateLimitEnabled}
              value={values.rateLimitWindow}
              onChange={(e) => set("rateLimitWindow", Number(e.target.value))}
            />
          </div>
        </div>
        <p className="text-sm text-muted-foreground">
          {values.rateLimitEnabled
            ? t("detail.zalo.rateLimit.summary", {
                defaultValue: "At most {{max}} sends every {{window}} seconds. Default: {{defMax}} every {{defWindow}} seconds.",
                max: toPositiveInt(values.rateLimitMax, ZALO_RATE_LIMIT_DEFAULT_MAX),
                window: toPositiveInt(values.rateLimitWindow, ZALO_RATE_LIMIT_DEFAULT_WINDOW),
                defMax: ZALO_RATE_LIMIT_DEFAULT_MAX,
                defWindow: ZALO_RATE_LIMIT_DEFAULT_WINDOW,
              })
            : t("detail.zalo.rateLimit.off", {
                defaultValue: "Off — messages are sent as fast as the agent produces them. A burst can be rejected by Zalo.",
              })}
        </p>
      </section>

      {/* Status reaction */}
      <section className="space-y-4 border-t pt-6">
        <SettingRow
          id="zalo-reaction"
          title={t("detail.zalo.reaction.title", { defaultValue: "Status reaction" })}
          description={t("detail.zalo.reaction.description", {
            defaultValue:
              "React to the customer's message while the agent is working on it. When the reply is sent, the reaction is removed or changed, as chosen below.",
          })}
          checked={values.reactionEnabled}
          onCheckedChange={(v) => set("reactionEnabled", v)}
        />
        <div className="space-y-3">
          <p className="text-sm">
            {t("detail.zalo.reaction.selectedWorking", { defaultValue: "While working:" })}{" "}
            <span className="text-lg" aria-hidden>{selected?.glyph}</span>{" "}
            <span className="font-medium">{selected?.name}</span>{" "}
            <code className="text-xs text-muted-foreground">{selected?.value}</code>
          </p>
          <div className="space-y-1.5">
            <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
              {t("detail.zalo.reaction.basic", { defaultValue: "Quick reactions" })}
            </p>
            {emojiGrid(basic, values.reactionEmoji, pickWorking, !values.reactionEnabled)}
          </div>
          <div className="space-y-1.5">
            <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
              {t("detail.zalo.reaction.extended", {
                defaultValue: "More reactions ({{count}})",
                count: extended.length,
              })}
            </p>
            {emojiGrid(extended, values.reactionEmoji, pickWorking, !values.reactionEnabled)}
          </div>
          <div className="space-y-3 border-t pt-4">
            <div className="space-y-1.5">
              <Label htmlFor="zalo-reaction-done" className="text-sm font-medium">
                {t("detail.zalo.reaction.doneTitle", { defaultValue: "When the bot has replied" })}
              </Label>
              <Select
                value={values.reactionDoneMode}
                onValueChange={(v) => set("reactionDoneMode", v as ZaloSettingsValues["reactionDoneMode"])}
                disabled={!values.reactionEnabled}
              >
                <SelectTrigger id="zalo-reaction-done" className="w-full sm:w-80">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="remove">
                    {t("detail.zalo.reaction.doneRemove", { defaultValue: "Remove the reaction" })}
                  </SelectItem>
                  <SelectItem value="change">
                    {t("detail.zalo.reaction.doneChange", { defaultValue: "Change it to another reaction" })}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            {doneChange && (
              <div className="space-y-3">
                <p className="text-sm">
                  {t("detail.zalo.reaction.selectedDone", { defaultValue: "After replying:" })}{" "}
                  <span className="text-lg" aria-hidden>{selectedDone?.glyph}</span>{" "}
                  <span className="font-medium">{selectedDone?.name}</span>{" "}
                  <code className="text-xs text-muted-foreground">{selectedDone?.value}</code>
                </p>
                <div className="space-y-1.5">
                  <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
                    {t("detail.zalo.reaction.basic", { defaultValue: "Quick reactions" })}
                  </p>
                  {emojiGrid(basic, values.reactionDoneEmoji, pickDone, !values.reactionEnabled)}
                </div>
                <div className="space-y-1.5">
                  <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
                    {t("detail.zalo.reaction.extended", {
                      defaultValue: "More reactions ({{count}})",
                      count: extended.length,
                    })}
                  </p>
                  {emojiGrid(extended, values.reactionDoneEmoji, pickDone, !values.reactionEnabled)}
                </div>
                <p className="text-xs text-muted-foreground">
                  {t("detail.zalo.reaction.doneNote", {
                    defaultValue: "If the run fails, the reaction is removed instead.",
                  })}
                </p>
              </div>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            {t("detail.zalo.reaction.note", {
              defaultValue:
                "{{zca}} reactions from zca plus {{emoji}} emoji reactions. For the zca reactions the pictures here are the closest standard emoji; Zalo shows its own artwork.",
              zca: ZALO_ZCA_REACTION_COUNT,
              emoji: zaloReactionOptions.length - ZALO_ZCA_REACTION_COUNT,
            })}
          </p>
        </div>
      </section>

      {/* Reply behaviour */}
      <section className="space-y-4 border-t pt-6">
        <div className="space-y-1.5">
          <Label htmlFor="zalo-quote-reply" className="text-sm font-medium">
            {t("detail.zalo.quote.title", { defaultValue: "Reply as quote" })}
          </Label>
          <p className="text-sm text-muted-foreground">
            {t("detail.zalo.quote.description", {
              defaultValue: "Send the first message of each reply as a quote of the message being answered.",
            })}
          </p>
          <Select value={values.quoteReply} onValueChange={(v) => set("quoteReply", v as ZaloSettingsValues["quoteReply"])}>
            <SelectTrigger id="zalo-quote-reply" className="w-full sm:w-72">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="group">{t("detail.zalo.quote.group", { defaultValue: "In groups only" })}</SelectItem>
              <SelectItem value="all">{t("detail.zalo.quote.all", { defaultValue: "Groups and direct messages" })}</SelectItem>
              <SelectItem value="off">{t("detail.zalo.quote.off", { defaultValue: "Off" })}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <SettingRow
          id="zalo-text-style"
          title={t("detail.zalo.textStyle.title", { defaultValue: "Text formatting" })}
          description={t("detail.zalo.textStyle.description", {
            defaultValue:
              "Show bold, italic, underline, strikethrough, headings and colour (red, orange, yellow, green) in the bot's messages. When off, messages are sent as plain text.",
          })}
          checked={values.textStyle}
          onCheckedChange={(v) => set("textStyle", v)}
        />
        <SettingRow
          id="zalo-send-seen"
          title={t("detail.zalo.seen.title", { defaultValue: "Mark messages as seen" })}
          description={t("detail.zalo.seen.description", {
            defaultValue: "Send a seen receipt for messages the agent handles.",
          })}
          checked={values.sendSeen}
          onCheckedChange={(v) => set("sendSeen", v)}
        />
        <SettingRow
          id="zalo-identity-sync"
          title={t("detail.zalo.identitySync.title", { defaultValue: "Recognise people across bot accounts" })}
          description={t("detail.zalo.identitySync.description", {
            defaultValue:
              "Store each sender's Zalo global ID and re-link people already in the directory when this channel moves to another Zalo account. Makes two extra profile requests the first time a sender is seen.",
          })}
          checked={values.identitySync}
          onCheckedChange={(v) => set("identitySync", v)}
        />
      </section>

      <div className="flex items-center justify-end gap-3">
        <p className="text-xs text-muted-foreground">
          {t("detail.zalo.restartNote", { defaultValue: "Saving reconnects this Zalo account." })}
        </p>
        <Button onClick={handleSave} disabled={saving || !dirty}>
          {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
          {saving
            ? t("detail.zalo.saving", { defaultValue: "Saving..." })
            : t("detail.zalo.save", { defaultValue: "Save settings" })}
        </Button>
      </div>
    </div>
  );
}
