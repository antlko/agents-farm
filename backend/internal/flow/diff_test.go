package flow

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
)

const samplePatch = `diff --git a/main.go b/main.go
index 1111111111111111111111111111111111111111..2222222222222222222222222222222222222222 100644
--- a/main.go
+++ b/main.go
@@ -1,2 +1,3 @@
 package main
-var a = 1
+var a = 2
+var b = 3
diff --git a/pkg/x_test.go b/pkg/x_test.go
new file mode 100644
index 0000000000000000000000000000000000000000..3333333333333333333333333333333333333333
--- /dev/null
+++ b/pkg/x_test.go
@@ -0,0 +1 @@
+package pkg
diff --git a/old.txt b/new.txt
similarity index 100%
rename from old.txt
rename to new.txt
diff --git a/img.png b/img.png
new file mode 100644
index 0000000000000000000000000000000000000000..4444444444444444444444444444444444444444
GIT binary patch
literal 4
LcmZQz00001
`

func TestParseDiff(t *testing.T) {
	fs := ParseDiff([]byte(samplePatch))
	if len(fs) != 4 {
		t.Fatalf("files: %d %+v", len(fs), fs)
	}
	if f := fs[0]; f.Path != "main.go" || f.Additions != 2 || f.Deletions != 1 || f.Status != dto.FileModified || f.IsTest {
		t.Fatalf("main.go: %+v", f)
	}
	if f := fs[1]; f.Path != "pkg/x_test.go" || f.Status != dto.FileAdded || !f.IsTest || f.Additions != 1 {
		t.Fatalf("test file: %+v", f)
	}
	if f := fs[2]; f.Status != dto.FileRenamed || f.Path != "new.txt" || f.OldPath == nil || *f.OldPath != "old.txt" {
		t.Fatalf("rename: %+v", f)
	}
	if f := fs[3]; !f.Binary || f.Path != "img.png" {
		t.Fatalf("binary: %+v", f)
	}
	if !TestsChanged([]byte(samplePatch)) {
		t.Fatal("tests changed not detected")
	}
}

func TestParseDiffTruncatesPerFile(t *testing.T) {
	big := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -0,0 +1,100000 @@\n" + strings.Repeat("+line of text here\n", 100000)
	fs := ParseDiff([]byte(big))
	if len(fs) != 1 || !fs[0].Truncated || len(fs[0].Patch) > dto.MaxDiffBytesPerFile || fs[0].Additions != 100000 {
		t.Fatalf("truncate: files=%d trunc=%v len=%d add=%d", len(fs), fs[0].Truncated, len(fs[0].Patch), fs[0].Additions)
	}
	if ParseDiff(nil) == nil {
		t.Fatal("must return a non-nil slice")
	}
}

func TestIsTestPath(t *testing.T) {
	for p, want := range map[string]bool{
		"a_test.go": true, "web/x.test.ts": true, "web/x.spec.tsx": true, "pkg/test_foo.py": true,
		"tests/a.txt": true, "src/__tests__/a.js": true, "e2e/run.sh": true, "src/test/x": true,
		"src/latest.go": false, "contest/a.go": false, "main.go": false,
	} {
		if IsTestPath(p) != want {
			t.Errorf("%s: want %v", p, want)
		}
	}
}
