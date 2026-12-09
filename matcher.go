package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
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
	ID        int64   `json:"id"`
	Word      string  `json:"word"`
	WholeWord bool    `json:"whole_word"`
	Enabled   bool    `json:"enabled"`
	MaxPrice  float64 `json:"max_price"` // 0 = sem teto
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

// priceRe only reads amounts prefixed by R$: bare numbers (8GB, 3200MHz) are not prices.
var priceRe = regexp.MustCompile(`(?i)R\$\s*(\d{1,3}(?:\.\d{3})+|\d+)(?:,(\d{1,2}))?(\s*k\b)?`)

// MinPrice returns the lowest R$ amount in text.
func MinPrice(text string) (float64, bool) {
	min, found := 0.0, false
	for _, m := range priceRe.FindAllStringSubmatch(text, -1) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ".", "")+"."+m[2]+"0", 64)
		if err != nil {
			continue
		}
		if m[3] != "" {
			v *= 1000
		}
		if !found || v < min {
			min, found = v, true
		}
	}
	return min, found
}

func containsWord(text string, k Keyword) bool {
	if !k.WholeWord {
		return strings.Contains(strings.ToLower(text), strings.ToLower(k.Word))
	}
	re, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(k.Word) + `($|[^\p{L}\p{N}_])`)
	return err == nil && re.MatchString(text)
}

// MatchKeyword returns the first enabled keyword found in text (case-insensitive)
// whose price ceiling, if any, is respected.
func MatchKeyword(text string, kws []Keyword) (string, bool) {
	for _, k := range kws {
		if !k.Enabled || k.Word == "" || !containsWord(text, k) {
			continue
		}
		if k.MaxPrice > 0 {
			if p, ok := MinPrice(text); !ok || p > k.MaxPrice {
				continue
			}
		}
		return k.Word, true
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
