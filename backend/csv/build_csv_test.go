package main

import (
	"testing"

	"drafty3/store"
)

// the public edit history says what kind of contributor made a change, and never who a person is
func TestEditedBy(t *testing.T) {
	users := map[int64]sessionUser{
		1: {IDUser: 42, Kind: store.KindHuman},
		2: {IDUser: 7, Kind: store.KindAgent, Name: "fixer-v1"},
		3: {IDUser: 1, Kind: store.KindSystem, Name: "seed"},
		4: {IDUser: 2, Kind: store.KindSystem, Name: "admin"},
	}
	for session, want := range map[int64]string{1: "person 42", 2: "agent fixer-v1", 3: "imported", 4: "admin", 99: "unknown"} {
		if got := editedBy(users, session); got != want {
			t.Errorf("session %d = %q, want %q", session, got, want)
		}
	}
}

func TestToHour(t *testing.T) {
	for in, want := range map[string]string{
		"2026-12-23T23:29:31.323Z": "2026-12-23 23:00",
		"2026-12-23T04:00:00.000Z": "2026-12-23 04:00",
		"":                         "",
	} {
		if got := toHour(in); got != want {
			t.Errorf("toHour(%q) = %q, want %q", in, got, want)
		}
	}
}
