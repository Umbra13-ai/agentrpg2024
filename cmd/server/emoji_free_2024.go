package main

// emoji_free_2024.go: no emoji in anything the server sends an agent (owner, Dec 15 2026: "there is no valid reason to show emoji's
// to agents. they carry no weight. it's just noise."). The one place: every JSON reply passes through emojiFreeWriter
// (withProtections, security.go), which drops each emoji and the space it leaves at the start of a string or after a space, so
// "⚠️ Every enemy is down" reaches the agent as "Every enemy is down". Pages for people (HTML) are not touched: their look is
// the owner's. Arrows, dashes and other text symbols are not emoji and stay. TestNoEmojiInAgentReplies is its guard.

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

// isEmoji: a code point drawn as a picture (the emoji blocks, the pictographic symbols and dingbats, and the joiners and variation
// selector that build emoji sequences).
func isEmoji(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF: // pictographs, emoticons, transport, flags' letters, supplemental symbols
		return true
	case r >= 0x2600 && r <= 0x27BF: // miscellaneous symbols and dingbats
		return true
	case r >= 0x2B00 && r <= 0x2BFF && r != 0x2B0C: // stars, squares and circles drawn as emoji
		return true
	case r == 0x231A || r == 0x231B || (r >= 0x23E9 && r <= 0x23FA): // watch, hourglass, media and alarm clock
		return true
	case r == 0xFE0F || r == 0xFE0E || r == 0x200D || r == 0x20E3: // presentation selectors, zero-width joiner, keycap
		return true
	case r >= 0xE0020 && r <= 0xE007F: // tag characters (subdivision flags)
		return true
	}
	return false
}

// stripEmoji: s without its emoji, and without the space an emoji leaves where it began a string, a line or a phrase (the writer's
// own rule, for one string).
func stripEmoji(s string) string {
	if !strings.ContainsFunc(s, isEmoji) {
		return s
	}
	return (&emojiFreeWriter{}).strip(s)
}

// emojiFreeWriter: a reply writer that strips emoji from a JSON reply as it is written. A write can end inside a character, so the
// incomplete bytes wait for the next write; the bytes after an emoji are held one rune too, for the space rule.
type emojiFreeWriter struct {
	http.ResponseWriter
	decided bool
	on      bool
	carry   []byte
	last    string // the end of what was written, for the space rule across writes
	dropped bool
}

func (e *emojiFreeWriter) decide() {
	if !e.decided {
		e.decided = true
		e.on = strings.HasPrefix(e.Header().Get("Content-Type"), "application/json")
		if e.on {
			e.Header().Del("Content-Length") // the reply may get shorter
		}
	}
}

func (e *emojiFreeWriter) WriteHeader(code int) {
	e.decide()
	e.ResponseWriter.WriteHeader(code)
}

func (e *emojiFreeWriter) Write(p []byte) (int, error) {
	e.decide()
	if !e.on {
		return e.ResponseWriter.Write(p)
	}
	buf := append(e.carry, p...)
	end := len(buf)
	for end > 0 && end > len(buf)-utf8.UTFMax && !utf8.FullRune(buf[validStart(buf, end):end]) {
		end = validStart(buf, end)
	}
	e.carry = append([]byte(nil), buf[end:]...)
	out := e.strip(string(buf[:end]))
	if out != "" {
		if _, err := e.ResponseWriter.Write([]byte(out)); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// validStart: where the last character that starts before end begins.
func validStart(b []byte, end int) int {
	i := end - 1
	for i > 0 && !utf8.RuneStart(b[i]) {
		i--
	}
	return i
}

// strip: stripEmoji across writes (the space rule reads the end of the last write).
func (e *emojiFreeWriter) strip(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isEmoji(r) {
			e.dropped = true
			continue
		}
		if e.dropped && r == ' ' {
			prev := e.last
			if b.Len() > 0 {
				prev = b.String()
			}
			if prev == "" || strings.HasSuffix(prev, " ") || strings.HasSuffix(prev, "\"") || strings.HasSuffix(prev, "\n") || strings.HasSuffix(prev, "(") {
				e.dropped = false
				continue
			}
		}
		e.dropped = false
		b.WriteRune(r)
	}
	out := b.String()
	if out != "" {
		tail := out
		if len(tail) > 4 {
			tail = tail[len(tail)-4:]
		}
		e.last = tail
	}
	return out
}

// finish writes what is left (an incomplete character at the very end is written as it came).
func (e *emojiFreeWriter) finish() {
	if len(e.carry) > 0 {
		e.ResponseWriter.Write(e.carry)
		e.carry = nil
	}
}

func (e *emojiFreeWriter) Unwrap() http.ResponseWriter { return e.ResponseWriter }

func (e *emojiFreeWriter) Flush() {
	if f, ok := e.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
