package config

import "testing"

// setup reads the file, may wait for answers for minutes and writes it back: a profile the farm added
// meanwhile must stay, and only what setup changed is written.
func TestSaveMergedKeepsAProfileAddedMeanwhile(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	start := Default()
	start.Server, start.Name = "https://farm.example.ts.net", "w"
	start.Profiles["claude"] = Profile{Harness: "claude"}
	if err := Save(p, start); err != nil {
		t.Fatal(err)
	}
	before := start.Clone()
	after := start.Clone()
	after.Profiles["codex"] = Profile{Harness: "codex"} // what setup adds
	after.Slots = 3
	// meanwhile the daemon adds a local profile
	if err := Update(p, func(c *Config) error {
		c.Profiles["local-a"] = Profile{Harness: "opencode", Endpoint: "http://h:1", Model: "m"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := SaveMerged(p, before, after); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Profiles["local-a"]; !ok || got.Profiles["codex"].Harness != "codex" || got.Slots != 3 || got.Profiles["claude"].Harness != "claude" {
		t.Fatalf("%+v", got)
	}
	// a profile setup removed is removed, one it did not touch stays
	gone := got.Clone()
	delete(gone.Profiles, "codex")
	if err := SaveMerged(p, got, gone); err != nil {
		t.Fatal(err)
	}
	if got, _ = Load(p); got.Profiles["codex"].Harness != "" || got.Profiles["local-a"].Model != "m" {
		t.Fatalf("%+v", got.Profiles)
	}
}
