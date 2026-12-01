package chatcmd

import "strings"

// maxNameLen bounds the command word. Anything longer is prose, not a command.
const maxNameLen = 20

// Parse decides whether a chat message is a slash command.
//
// It returns the canonical command name and the argument text. A message that
// only looks like a command — a file path, a date, a fraction — is left alone
// and reported as not a command, because turning it into a "no such command"
// reply would swallow a real message. A message that is clearly meant as a
// command but names one that does not exist comes back as Unknown, so the
// gateway can say so itself rather than leaving the model to invent an answer.
//
// The rules a command word must satisfy:
//   - the message starts with "/" (after surrounding space);
//   - it starts with an ASCII letter or "?" — so "/7" (the tail of "24/7")
//     and "/2024-01-01 09:00" are not commands;
//   - everything up to the first space is ASCII letters, digits, "_", "-" or
//     "?" — so "/Users/me/file" is not a command;
//   - that word is at most maxNameLen characters.
//
// Parse does not look for @mentions. A channel that lets people type a
// mention in front of a command removes it first, using the mention positions
// the platform reports — never by guessing where a display name ends, which
// turned "@Khởi Tâm bot để chạy 24/7 …" into the command "/7".
func Parse(text string) (name, args string, ok bool) {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "/") {
		return "", "", false
	}
	s = s[1:]

	// The command word runs to the first whitespace.
	end := strings.IndexFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	word := s
	rest := ""
	if end >= 0 {
		word = s[:end]
		rest = strings.TrimSpace(s[end:])
	}
	if word == "" || len(word) > maxNameLen || !startsCommandWord(word[0]) || !isCommandWord(word) {
		return "", "", false
	}

	if cmd, found := Lookup(word); found {
		return cmd.Name, rest, true
	}
	return Unknown, word, true
}

// startsCommandWord reports whether c may open a command word. A digit may
// not: a slash followed by a number is a date, a fraction or "24/7".
func startsCommandWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '?'
}

// isCommandWord reports whether every byte of w may appear in a command word.
// Only ASCII is accepted: a Vietnamese word with diacritics is prose.
func isCommandWord(w string) bool {
	for i := 0; i < len(w); i++ {
		c := w[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_', c == '-', c == '?':
		default:
			return false
		}
	}
	return true
}
