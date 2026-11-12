// Reactions available for the status reaction: the six quick reactions, the
// four Unicode-emoji reactions (sent as the emoji character itself, with a
// stable rType derived on the server), then the rest of the 54-icon zca-js
// Reactions enum. `value` is the icon code Zalo expects on the wire. For the
// zca-js icons the glyph is the closest Unicode emoji, for display only.
export interface ZaloReactionOption {
  value: string;
  name: string;
  glyph: string;
}

export const DEFAULT_ZALO_REACTION = "/-strong";

/** Reaction left on the message after the reply, in "change" mode. Mirrors the server default. */
export const DEFAULT_ZALO_DONE_REACTION = "/-ok";

/** The first entries shown as the quick row: six zca-js basics + four emoji reactions. */
export const ZALO_BASIC_REACTION_COUNT = 10;

/** How many of the options come from the zca-js Reactions enum. */
export const ZALO_ZCA_REACTION_COUNT = 54;

export const zaloReactionOptions: ZaloReactionOption[] = [
  { value: "/-heart", name: "Heart", glyph: "❤️" },
  { value: "/-strong", name: "Like", glyph: "👍" },
  { value: ":>", name: "Haha", glyph: "😆" },
  { value: ":o", name: "Wow", glyph: "😮" },
  { value: ":-((", name: "Cry", glyph: "😭" },
  { value: ":-h", name: "Angry", glyph: "😡" },
  { value: "💗", name: "Pink Heart", glyph: "💗" },
  { value: "👀", name: "Eyes", glyph: "👀" },
  { value: "🥥", name: "Coconut", glyph: "🥥" },
  { value: "🦞", name: "Lobster", glyph: "🦞" },
  { value: ":-*", name: "Kiss", glyph: "😘" },
  { value: ":')", name: "Tears Of Joy", glyph: "😂" },
  { value: "/-shit", name: "Shit", glyph: "💩" },
  { value: "/-rose", name: "Rose", glyph: "🌹" },
  { value: "/-break", name: "Broken Heart", glyph: "💔" },
  { value: "/-weak", name: "Dislike", glyph: "👎" },
  { value: ";xx", name: "Love", glyph: "😍" },
  { value: ";-/", name: "Confused", glyph: "😕" },
  { value: ";-)", name: "Wink", glyph: "😉" },
  { value: "/-fade", name: "Fade", glyph: "🥀" },
  { value: "/-li", name: "Sun", glyph: "☀️" },
  { value: "/-bd", name: "Birthday", glyph: "🎂" },
  { value: "/-bome", name: "Bomb", glyph: "💣" },
  { value: "/-ok", name: "Ok", glyph: "👌" },
  { value: "/-v", name: "Peace", glyph: "✌️" },
  { value: "/-thanks", name: "Thanks", glyph: "🙇" },
  { value: "/-punch", name: "Punch", glyph: "👊" },
  { value: "/-share", name: "Share", glyph: "🔁" },
  { value: "_()_", name: "Pray", glyph: "🙏" },
  { value: "/-no", name: "No", glyph: "🚫" },
  { value: "/-bad", name: "Bad", glyph: "😖" },
  { value: "/-loveu", name: "Love You", glyph: "🤟" },
  { value: "--b", name: "Sad", glyph: "😞" },
  { value: ":((", name: "Very Sad", glyph: "😢" },
  { value: "x-)", name: "Cool", glyph: "😎" },
  { value: "8-)", name: "Nerd", glyph: "🤓" },
  { value: ";-d", name: "Big Smile", glyph: "😁" },
  { value: "b-)", name: "Sunglasses", glyph: "🕶️" },
  { value: ":--|", name: "Neutral", glyph: "😐" },
  { value: "p-(", name: "Sad Face", glyph: "🙁" },
  { value: ":-bye", name: "Bye", glyph: "👋" },
  { value: "|-)", name: "Sleepy", glyph: "😴" },
  { value: ":wipe", name: "Wipe", glyph: "😅" },
  { value: ":-dig", name: "Dig", glyph: "👃" },
  { value: "&-(", name: "Anguish", glyph: "😧" },
  { value: ":handclap", name: "Handclap", glyph: "👏" },
  { value: ">-|", name: "Angry Face", glyph: "😠" },
  { value: ":-f", name: "F Chair", glyph: "🪑" },
  { value: ":-l", name: "L Chair", glyph: "🪑" },
  { value: ":-r", name: "R Chair", glyph: "🪑" },
  { value: ";-x", name: "Silent", glyph: "🤐" },
  { value: ":-o", name: "Surprise", glyph: "😲" },
  { value: ";-s", name: "Embarrassed", glyph: "😳" },
  { value: ";-a", name: "Afraid", glyph: "😨" },
  { value: ":-<", name: "Sad2", glyph: "☹️" },
  { value: ":))", name: "Big Laugh", glyph: "🤣" },
  { value: "$-)", name: "Rich", glyph: "🤑" },
  { value: "/-beer", name: "Beer", glyph: "🍺" },
];
