package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

const (
	DedupWindow   = 10 * time.Minute
	MaxSnippetLen = 500
)

type Keyword struct {
	ID        int64  `json:"id"`
	Word      string `json:"word"`
	WholeWord bool   `json:"whole_word"`
	Enabled   bool   `json:"enabled"`
}

// ExtractText returns text from plain, extended and media-caption messages.
func ExtractText(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	switch {
	case m.GetConversation() != "":
		return m.GetConversation()
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetText()
	case m.GetImageMessage() != nil:
		return m.GetImageMessage().GetCaption()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage().GetCaption()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage().GetCaption()
	}
	return ""
}

// MatchKeyword returns the first enabled keyword found in text (case-insensitive).
func MatchKeyword(text string, kws []Keyword) (string, bool) {
	for _, k := range kws {
		if !k.Enabled || k.Word == "" {
			continue
		}
		if k.WholeWord {
			re, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(k.Word) + `($|[^\p{L}\p{N}_])`)
			if err == nil && re.MatchString(text) {
				return k.Word, true
			}
			continue
		}
		if strings.Contains(strings.ToLower(text), strings.ToLower(k.Word)) {
			return k.Word, true
		}
	}
	return "", false
}

func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Dedup remembers hashes of recently alerted messages.
type Dedup struct {
	mu     sync.Mutex
	seen   map[string]time.Time
	window time.Duration
	now    func() time.Time
}

func NewDedup(window time.Duration) *Dedup {
	return &Dedup{seen: map[string]time.Time{}, window: window, now: time.Now}
}

// Seen reports whether (chat,text) was already seen in the window; records it otherwise.
func (d *Dedup) Seen(chat, text string) bool {
	sum := sha256.Sum256([]byte(chat + "\x00" + text))
	key := hex.EncodeToString(sum[:])
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for k, t := range d.seen { // ponytail: O(n) sweep, fine at alert volumes
		if now.Sub(t) > d.window {
			delete(d.seen, k)
		}
	}
	if _, ok := d.seen[key]; ok {
		return true
	}
	d.seen[key] = now
	return false
}
