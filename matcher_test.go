package main

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestExtractText(t *testing.T) {
	cases := map[string]*waE2E.Message{
		"a": {Conversation: proto.String("a")},
		"b": {ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("b")}},
		"c": {ImageMessage: &waE2E.ImageMessage{Caption: proto.String("c")}},
		"d": {VideoMessage: &waE2E.VideoMessage{Caption: proto.String("d")}},
		"e": {DocumentMessage: &waE2E.DocumentMessage{Caption: proto.String("e")}},
		"":  nil,
	}
	for want, m := range cases {
		if got := ExtractText(m); got != want {
			t.Errorf("want %q got %q", want, got)
		}
	}
}

func TestMatchKeyword(t *testing.T) {
	kws := []Keyword{
		{Word: "DDR5", Enabled: true},
		{Word: "ram", WholeWord: true, Enabled: true},
		{Word: "off", Enabled: false},
	}
	if w, ok := MatchKeyword("Vendo ddr5 32gb", kws); !ok || w != "DDR5" {
		t.Error("case-insensitive contains failed")
	}
	if _, ok := MatchKeyword("program", kws); ok {
		t.Error("whole word must not match inside program")
	}
	if _, ok := MatchKeyword("Memória RAM nova", kws); !ok {
		t.Error("whole word should match RAM")
	}
	if _, ok := MatchKeyword("turn off", kws); ok {
		t.Error("disabled keyword matched")
	}
}

func TestDedup(t *testing.T) {
	d := NewDedup(time.Minute)
	now := time.Now()
	d.now = func() time.Time { return now }
	if d.Seen("g", "x") {
		t.Error("first should not be seen")
	}
	if !d.Seen("g", "x") {
		t.Error("repeat should be seen")
	}
	now = now.Add(2 * time.Minute)
	if d.Seen("g", "x") {
		t.Error("after window should not be seen")
	}
}

func TestTruncate(t *testing.T) {
	if Truncate("abcdef", 3) != "abc…" || Truncate("ab", 3) != "ab" {
		t.Error("truncate")
	}
}

func TestParseTarget(t *testing.T) {
	if j, err := ParseTarget("+5511999999999"); err != nil || j.String() != "5511999999999@s.whatsapp.net" {
		t.Errorf("number: %v %v", j, err)
	}
	if _, err := ParseTarget("12abc"); err == nil {
		t.Error("invalid number accepted")
	}
	if _, err := ParseTarget("123@g.us"); err != nil {
		t.Error("jid rejected")
	}
}

func TestMatchKeywordMaxPrice(t *testing.T) {
	kws := []Keyword{{Word: "ddr4", Enabled: true, MaxPrice: 100}}
	cases := map[string]bool{
		"DDR4 8gb R$99":            true,
		"DDR4 R$100":               true,
		"DDR4 10x R$ 25 ou R$ 250": true,
		"DDR4 R$5.000":             false,
		"DDR4 R$5k":                false,
		"DDR4 8GB 3200MHz R$5000":  false,
		"DDR4 80 reais sem cifrao": false,
		"DDR4 R$99,90":             true,
		"DDR4 R$ 1.200,50":         false,
	}
	for text, want := range cases {
		if _, ok := MatchKeyword(text, kws); ok != want {
			t.Errorf("%q: want %v got %v", text, want, ok)
		}
	}
	kws[0].MaxPrice = 0
	if _, ok := MatchKeyword("DDR4 R$5000", kws); !ok {
		t.Error("sem teto deve trazer tudo")
	}
}
