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
//   - the message starts with "/" (after an optional leading @mention and
//     surrounding space);
//   - everything up to the first space is ASCII letters, digits, "_", "-" or
//     "?" — so "/Users/me/file" and "/2024-01-01 09:00" are not commands;
//   - that word is at most maxNameLen characters.
func Parse(text string) (name, args string, ok bool) {
	s := strings.TrimSpace(stripLeadingMention(text))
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
	if word == "" || len(word) > maxNameLen || !isCommandWord(word) {
		return "", "", false
	}

	if cmd, found := Lookup(word); found {
		return cmd.Name, rest, true
	}
	return Unknown, word, true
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

// stripLeadingMention removes an @mention typed in front of a command in a
// group chat ("@Khởi Tâm /model" → "/model"). Zalo mentions are plain text in
// the message body, and a display name may contain spaces, so the whole run up
// to the first "/" is dropped — but only when it starts with "@" and stays on
// one line, which no ordinary sentence does.
func stripLeadingMention(text string) string {
	s := strings.TrimLeft(text, " \t")
	if !strings.HasPrefix(s, "@") {
		return text
	}
	slash := strings.IndexByte(s, '/')
	if slash < 0 {
		return text
	}
	if strings.ContainsAny(s[:slash], "\n\r") {
		return text
	}
	return s[slash:]
}
