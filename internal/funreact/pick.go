package funreact

import (
	"encoding/json"
	"log/slog"
	"os"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

// Kind groups reactions by what they say.
type Kind string

const (
	KindGreet  Kind = "chao" // hello
	KindAsk    Kind = "hoi"  // a question back
	KindAck    Kind = "da"   // yes / heard you
	KindPraise Kind = "khen" // well done, nice
	KindTease  Kind = "treu" // a friendly poke
	KindOther  Kind = "khac" // from the file, with no kind given
)

// Reaction is one reaction the bot can drop. Key and Icon follow the list
// Ant CRM uses ("key", "rIcon"); the rType sent with the icon is derived
// from the icon itself (protocol.ReactionType), the same number Ant CRM
// computes, so a reaction never goes out as a bare string — which Zalo would
// take as "remove".
type Reaction struct {
	Key  string `json:"key"`
	Icon string `json:"rIcon"`
	Kind Kind   `json:"loai,omitempty"`
	// Safe reactions are the only ones dropped on the owner's messages: no
	// teasing the boss.
	Safe bool `json:"an_toan,omitempty"`
}

// Builtin is the company's list (from anh Thành, 2026-11-23). The three bold
// words are Unicode "mathematical sans-serif bold" letters, not styled text:
// they must stay byte-for-byte as they are. "Chịu 🫪" uses an emoji from
// Unicode 17, which older phones show as a box.
var Builtin = []Reaction{
	{Key: "chiu_dam", Icon: "𝗖𝗵ị𝘂", Kind: KindPraise},
	{Key: "show_dam", Icon: "𝗦𝗛𝗢𝗪", Kind: KindPraise, Safe: true},
	{Key: "vip_dam", Icon: "𝗩𝗶𝗽", Kind: KindPraise, Safe: true},
	{Key: "sao_do", Icon: "Sao Dọ💫", Kind: KindAsk},
	{Key: "chiu", Icon: "Chịu 🫪", Kind: KindTease},
	{Key: "em_nghe", Icon: "Em Nghe Ạ 🌟", Kind: KindAck, Safe: true},
	{Key: "da", Icon: "Dạ 💗", Kind: KindAck, Safe: true},
	{Key: "hoi_gian", Icon: "?💢", Kind: KindTease},
	{Key: "chao", Icon: "Chào", Kind: KindGreet, Safe: true},
	{Key: "hi", Icon: "Hi", Kind: KindGreet, Safe: true},
	{Key: "hoi", Icon: "Hỏi?", Kind: KindAsk},
	{Key: "hong_ne", Icon: "Hông nè", Kind: KindTease},
	{Key: "ko", Icon: "kó", Kind: KindTease},
	{Key: "riu", Icon: "riu", Kind: KindTease},
	{Key: "cham_hoi", Icon: "?", Kind: KindAsk},
}

// Table returns the reactions in use: the file set up for this gateway when
// it exists and reads cleanly, the built-in list otherwise. The file is the
// same JSON list as Ant CRM's (key, rIcon; rType and source are ignored),
// optionally with "loai" and "an_toan"; an entry with a known key and no
// "loai" keeps that key's kind. Read on every use — it is only consulted when
// a reaction is about to be dropped — so an edit needs no restart.
func Table() []Reaction {
	path := ReactionsFile()
	if path == "" {
		return Builtin
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("fun_reactions: cannot read the reaction list; using the built-in one", "file", path, "error", err)
		}
		return Builtin
	}
	var list []Reaction
	if err := json.Unmarshal(raw, &list); err != nil {
		slog.Warn("fun_reactions: reaction list is not valid JSON; using the built-in one", "file", path, "error", err)
		return Builtin
	}
	known := make(map[string]Reaction, len(Builtin))
	for _, b := range Builtin {
		known[b.Key] = b
	}
	out := make([]Reaction, 0, len(list))
	for _, r := range list {
		if strings.TrimSpace(r.Icon) == "" {
			continue
		}
		if r.Kind == "" {
			if b, ok := known[r.Key]; ok {
				r.Kind, r.Safe = b.Kind, r.Safe || b.Safe
			} else {
				r.Kind = KindOther
			}
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return Builtin
	}
	return out
}

// mood is what a message reads like, as far as picking a reaction goes.
type mood int

const (
	moodPlain mood = iota
	moodDown
	moodGood
	moodAsk
	moodGreet
	moodAck
)

var (
	greetPhrases = []string{"chao", "hello", "helo", "hi", "hey", "xin chao", "good morning", "morning"}
	// Accents are folded away before matching, so a word is only listed when
	// its folded form is not also an everyday word: "thuong" would catch
	// "bình thường", "dinh" "định", "tiec" "tiếc", "coc" "cốc trà sữa".
	goodPhrases = []string{
		"chot", "dat coc", "coc roi", "nhan coc", "ky hop dong", "ky hd", "ky duoc", "doanh so",
		"tien thuong", "duoc thuong", "nhan thuong", "chuc mung", "an mung", "deal", "thanh cong",
		"ngon", "dinh qua", "qua dinh", "dinh cao", "dep", "xinh", "tuyet voi", "xuat sac", "gioi qua",
		"hay qua", "qua da", "max", "pro", "vip", "show", "di tiec", "an tiec", "party",
	}
	ackPhrases = []string{
		"da", "ok", "oke", "okie", "okay", "vang", "cam on", "thanks", "thank", "tks", "nhan",
		"roi", "xong", "uh", "um", "yes",
	}
	// Words a Vietnamese question ends on.
	askTails = map[string]bool{
		"khong": true, "ko": true, "k": true, "chua": true, "nhi": true, "ha": true, "ta": true,
		"hong": true, "sao": true, "gi": true, "nao": true, "dau": true, "khum": true, "hok": true,
	}
)

func hasAny(folded string, phrases []string) bool {
	for _, p := range phrases {
		if strings.Contains(folded, " "+p+" ") {
			return true
		}
	}
	return false
}

func readMood(text string, image bool) mood {
	if motivation.SoundsDown(text) {
		return moodDown
	}
	if image {
		return moodGood
	}
	f := motivation.Fold(text)
	words := strings.Fields(f)
	switch {
	case hasAny(f, goodPhrases):
		return moodGood
	case strings.Contains(text, "?") || (len(words) > 0 && askTails[words[len(words)-1]]):
		return moodAsk
	case len(words) <= 8 && hasAny(f, greetPhrases):
		return moodGreet
	case len(words) <= 6 && hasAny(f, ackPhrases):
		return moodAck
	}
	return moodPlain
}

// weights says how likely each kind is for a mood. A kind left out is never
// chosen. Teasing is in the mix for questions and small talk, at half the
// weight of the friendly kinds; never for somebody who sounds down.
var weights = map[mood]map[Kind]int{
	moodDown:  {KindAck: 1},
	moodGood:  {KindPraise: 3, KindAck: 1},
	moodAsk:   {KindAsk: 2, KindTease: 1},
	moodGreet: {KindGreet: 3, KindAck: 1},
	moodAck:   {KindAck: 3, KindTease: 1},
	moodPlain: {KindAck: 2, KindPraise: 2, KindAsk: 1, KindTease: 1, KindOther: 1},
}

// Pick chooses a reaction for a message. owner limits the choice to the safe
// reactions. Somebody who sounds down only ever gets "Dạ 💗" (or another
// acknowledgement when the list has no "da"). It reports false when the list
// offers nothing that fits.
func Pick(text string, image, owner bool, table []Reaction, r Rand) (Reaction, bool) {
	m := readMood(text, image)
	pool := table
	if owner {
		pool = pool[:0:0]
		for _, x := range table {
			if x.Safe {
				pool = append(pool, x)
			}
		}
	}
	if m == moodDown {
		for _, x := range pool {
			if x.Key == "da" {
				return x, true
			}
		}
	}
	w := weights[m]
	if owner && m != moodGreet && m != moodDown {
		// Questions and small talk from the owner get a "heard you" or a
		// "nice" — a greeting back would be off.
		w = map[Kind]int{KindAck: 1, KindPraise: 1}
	}
	total := 0
	for _, x := range pool {
		total += w[x.Kind]
	}
	if total == 0 {
		return Reaction{}, false
	}
	n := r.IntN(total)
	for _, x := range pool {
		n -= w[x.Kind]
		if n < 0 {
			return x, true
		}
	}
	return Reaction{}, false
}
