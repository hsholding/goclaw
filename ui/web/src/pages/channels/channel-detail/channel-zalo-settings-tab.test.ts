import { describe, expect, it } from "vitest";
import { applyZaloSettings, readZaloSettings } from "./channel-zalo-settings-tab";
import { DEFAULT_ZALO_REACTION, zaloReactionOptions } from "../zalo/zalo-reactions";

describe("zalo settings tab", () => {
  it("applies server defaults to an empty config", () => {
    expect(readZaloSettings(null)).toEqual({
      rateLimitEnabled: true,
      rateLimitMax: 20,
      rateLimitWindow: 30,
      reactionEnabled: false,
      reactionEmoji: DEFAULT_ZALO_REACTION,
      reactionDoneMode: "remove",
      reactionDoneEmoji: "/-ok",
      quoteReply: "group",
      sendSeen: true,
      textStyle: true,
      identitySync: true,
    });
  });

  it("reads stored values and ignores an unknown emoji", () => {
    const v = readZaloSettings({
      rate_limit_enabled: false,
      rate_limit_max: 5,
      rate_limit_window_seconds: "10",
      reaction_level: "full",
      reaction_emoji: "nope",
      quote_reply: "all",
      send_seen: false,
      text_style: false,
      identity_sync: false,
    });
    expect(v.rateLimitEnabled).toBe(false);
    expect(v.rateLimitMax).toBe(5);
    expect(v.rateLimitWindow).toBe(10);
    expect(v.reactionEnabled).toBe(true);
    expect(v.reactionEmoji).toBe(DEFAULT_ZALO_REACTION);
    expect(v.quoteReply).toBe("all");
    expect(v.sendSeen).toBe(false);
    expect(v.textStyle).toBe(false);
    expect(v.identitySync).toBe(false);
  });

  it("writes settings back without touching other config keys", () => {
    const out = applyZaloSettings(
      { dm_policy: "allowlist", allow_from: ["1"] },
      { ...readZaloSettings(null), rateLimitMax: 99999, rateLimitWindow: 0, reactionEnabled: true, reactionEmoji: "/-heart" },
    );
    expect(out.dm_policy).toBe("allowlist");
    expect(out.allow_from).toEqual(["1"]);
    expect(out.rate_limit_max).toBe(1000); // clamped
    expect(out.rate_limit_window_seconds).toBe(30); // invalid → default
    expect(out.reaction_level).toBe("full");
    expect(out.reaction_emoji).toBe("/-heart");
  });

  it("lists the 54 zca reactions plus the 4 emoji reactions, with unique codes", () => {
    expect(zaloReactionOptions).toHaveLength(58);
    expect(new Set(zaloReactionOptions.map((o) => o.value)).size).toBe(58);
    expect(zaloReactionOptions.some((o) => o.value === DEFAULT_ZALO_REACTION)).toBe(true);
    // Positions 7–10: pink heart, eyes, coconut, lobster.
    expect(zaloReactionOptions.slice(6, 10).map((o) => o.value)).toEqual(["💗", "👀", "🥥", "🦞"]);
  });

  it("keeps an emoji reaction when reading config", () => {
    expect(readZaloSettings({ reaction_emoji: "🦞" }).reactionEmoji).toBe("🦞");
  });

  it("reads and writes the reaction-when-done setting", () => {
    const v = readZaloSettings({ reaction_done_mode: "change", reaction_done_emoji: "/-heart" });
    expect(v.reactionDoneMode).toBe("change");
    expect(v.reactionDoneEmoji).toBe("/-heart");
    // Unknown values fall back to the safe defaults.
    const bad = readZaloSettings({ reaction_done_mode: "explode", reaction_done_emoji: "nope" });
    expect(bad.reactionDoneMode).toBe("remove");
    expect(bad.reactionDoneEmoji).toBe("/-ok");
    const out = applyZaloSettings({}, { ...v, reactionDoneEmoji: "🦞" });
    expect(out.reaction_done_mode).toBe("change");
    expect(out.reaction_done_emoji).toBe("🦞");
  });
});
