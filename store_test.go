package main

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func newTestStore(t *testing.T) *Store {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	s, err := NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestKeywordsPersistAndUpdateLive(t *testing.T) {
	s := newTestStore(t)
	if err := s.AddKeyword("ddr4", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.AddKeyword("DDR4", false, 0); err == nil {
		t.Error("duplicate (case-insensitive) must fail")
	}
	k := s.Keywords()[0]
	_ = s.UpdateKeyword(k.ID, false, true, 0)
	if got := s.Keywords()[0]; got.Enabled || !got.WholeWord {
		t.Errorf("update not applied: %+v", got)
	}
	_ = s.DeleteKeyword(k.ID)
	if len(s.Keywords()) != 0 {
		t.Error("delete failed")
	}
}

func TestChats(t *testing.T) {
	s := newTestStore(t)
	_ = s.SetMonitored("1@g.us", "Grupo", true)
	if n, ok := s.ChatName("1@g.us"); !ok || n != "Grupo" {
		t.Error("monitored missing")
	}
	_ = s.SetMonitored("1@g.us", "", false)
	if _, ok := s.ChatName("1@g.us"); ok {
		t.Error("should be unmonitored")
	}
}

func TestTargets(t *testing.T) {
	s := newTestStore(t)
	_ = s.AddTarget("55@s.whatsapp.net", "eu")
	_ = s.AddTarget("66@s.whatsapp.net", "amigo")
	_ = s.AddTarget("66@s.whatsapp.net", "amigo2") // upsert, no duplicate
	got, _ := s.Targets()
	if len(got) != 2 || got[1].Label != "amigo2" {
		t.Errorf("targets: %+v", got)
	}
	_ = s.DeleteTarget("55@s.whatsapp.net")
	if got, _ = s.Targets(); len(got) != 1 {
		t.Error("delete failed")
	}
}
