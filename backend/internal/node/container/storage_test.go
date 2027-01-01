package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"0B": 0, "12.3kB (virtual 72MB)": 12300, "20.88GB": 20880000000, "1.788GB (100%)": 1788000000,
		"2MiB": 2 << 20, "1.5GiB": 1610612736, "": 0, "garbage": 0, "-3GB": 0, "5XB": 0, "100": 100, "3TB": 3000000000000,
	} {
		if got := ParseSize(in); got != want {
			t.Errorf("ParseSize(%q) = %d, want %d", in, got, want)
		}
	}
	if ParseSize("99999999PB") != 1<<50 {
		t.Error("a huge size is clamped")
	}
}

func TestIsDaemonDown(t *testing.T) {
	if !IsDaemonDown(ErrNotInstalled) || !IsDaemonDown(context.DeadlineExceeded) || !IsDaemonDown(&CmdError{Args: []string{"rm"}, Message: "Cannot connect to the Docker daemon at unix:///x"}) {
		t.Error("these mean Docker did not answer")
	}
	if IsDaemonDown(nil) || IsDaemonDown(errors.New("conflict: unable to delete, image is being used")) {
		t.Error("a refusal is not 'down'")
	}
}

func TestImageHoldEndsByItself(t *testing.T) {
	now := time.Now()
	imageHolds.mu.Lock()
	imageHolds.now = func() time.Time { return now }
	imageHolds.mu.Unlock()
	t.Cleanup(func() { imageHolds.mu.Lock(); imageHolds.now = time.Now; imageHolds.mu.Unlock() })
	HoldImage("redis:7")
	if !ImageHeld("redis:7") || ImageHeld("redis:8") {
		t.Fatal("held")
	}
	now = now.Add(imageHoldFor + time.Second)
	if ImageHeld("redis:7") {
		t.Error("a hold of a step that died does not last for ever")
	}
}

func fakeBin(t *testing.T, body string) *Docker {
	p := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Docker{Bin: p}
}

func TestBuildCacheReadsTheBuildCacheRow(t *testing.T) {
	d := fakeBin(t, `echo '{"Type":"Images","Reclaimable":"9GB (50%)","TotalCount":"2"}'
echo '{"Type":"Build Cache","Reclaimable":"20.88GB","Size":"30GB","TotalCount":"152"}'`)
	b, n, err := d.BuildCache(context.Background())
	if err != nil || b != 20880000000 || n != 152 {
		t.Fatalf("%d %d %v", b, n, err)
	}
	if _, _, err := fakeBin(t, `echo '{"Type":"Images"}'`).BuildCache(context.Background()); err == nil {
		t.Error("no Build Cache row is an error, not an empty cache")
	}
}
