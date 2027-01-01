package state

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPulledImages(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.AddPulledImage("redis:7")
	db.AddPulledImage("redis:7") // twice is once
	db.AddPulledImage("postgres:17")
	db.AddPulledImage("")
	db.Set("other", "x")
	got, _ := db.PulledImages()
	if strings.Join(got, ",") != "postgres:17,redis:7" {
		t.Fatalf("%v", got)
	}
	db.DropPulledImage("redis:7")
	if got, _ = db.PulledImages(); strings.Join(got, ",") != "postgres:17" {
		t.Fatalf("%v", got)
	}
}
