package nodeapi_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/files"
	"agent-farm/internal/protocol"
	"agent-farm/internal/testkit"
)

// Log times: one entry per second at the offset the chunk was stored at; the offset is
// the stored file's, so a log that was cut stops getting entries and keeps the old ones.
func TestLogChunksRecordTheirTimeOncePerSecond(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	post := func(off int, data string) {
		t.Helper()
		if resp, body := e.do("POST", stepPath(a, "/logs", fmt.Sprintf("&offset=%d", off)), []byte(data), nil); resp.StatusCode != 200 {
			t.Fatalf("%d %s", resp.StatusCode, body)
		}
	}
	rel := files.LogTimesPath(a.TaskID, a.StepID, a.Attempt)
	t0 := e.k.Clock.Now().Unix()
	post(0, "hello ")
	post(6, "world\n") // the same second
	e.k.Clock.Advance(3 * time.Second)
	post(12, "later\n")
	got, err := e.k.Files.ReadLogTimes(rel, 0)
	e.k.Must(err)
	if fmt.Sprint(got) != fmt.Sprintf("[[0 %d] [12 %d]]", t0, t0+3) {
		t.Fatalf("times %v", got)
	}
	// a rejected chunk (a repeated offset) writes nothing
	e.k.Clock.Advance(5 * time.Second)
	if resp, _ := e.do("POST", stepPath(a, "/logs", "&offset=3"), []byte("dup"), nil); resp.StatusCode != 409 {
		t.Fatal("mismatch expected")
	}
	if got, _ := e.k.Files.ReadLogTimes(rel, 0); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	// the stored size is what counts: a failure to save times does not fail the upload
	e.k.Must(e.k.Files.Remove(rel))
	post(18, "x")
}

func TestLogTimesStopWhenTheLogIsCutAndKeepStoredOffsets(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	rel := files.LogTimesPath(a.TaskID, a.StepID, a.Attempt)
	chunk := strings.Repeat("y", 256<<10)
	off := 0
	for i := 0; i < 205; i++ {
		e.k.Clock.Advance(time.Second)
		if resp, body := e.do("POST", stepPath(a, "/logs", fmt.Sprintf("&offset=%d", off)), []byte(chunk), nil); resp.StatusCode != 200 {
			t.Fatalf("chunk %d: %d %s", i, resp.StatusCode, body)
		}
		off += len(chunk)
	}
	times, err := e.k.Files.ReadLogTimes(rel, 0)
	e.k.Must(err)
	stored := e.k.Files.Size(files.LogPath(a.TaskID, a.StepID, a.Attempt))
	if len(times) < 190 || len(times) > 205 {
		t.Fatalf("one entry per stored chunk: %d", len(times))
	}
	for i, tm := range times {
		if tm[0] < 0 || tm[0] >= stored || (i > 0 && (tm[0] <= times[i-1][0] || tm[1] <= times[i-1][1])) {
			t.Fatalf("entry %d %v is not inside the stored log (%d) or not ascending", i, tm, stored)
		}
		if tm[0] != int64(i)*int64(len(chunk)) {
			t.Fatalf("entry %d: offset %d, want the stored offset %d", i, tm[0], int64(i)*int64(len(chunk)))
		}
	}
}

// The changes of a step that was canceled a moment ago are taken in, once, from its worker.
func TestPutPatchForACanceledRun(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	e.k.Must(e.k.F.Cancel(e.k.Ctx, a.TaskID))
	// an empty body keeps nothing
	if resp, body := e.do("PUT", stepPath(a, "/patch", ""), nil, nil); resp.StatusCode != 409 || !strings.Contains(string(body), "stale_attempt") {
		t.Fatalf("empty: %d %s", resp.StatusCode, body)
	}
	// another worker's step
	e.k.Worker("other", 1, nil)
	if resp, _ := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), map[string]string{"Authorization": "Bearer fnk_other"}); resp.StatusCode != 409 {
		t.Fatalf("another worker: %d", resp.StatusCode)
	}
	if e.k.Reload(a.TaskID).PatchPath != nil {
		t.Fatal("nothing kept from another worker")
	}
	resp, body := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), nil)
	if resp.StatusCode != 200 {
		t.Fatalf("put: %d %s", resp.StatusCode, body)
	}
	got := e.k.Reload(a.TaskID)
	if got.Status != "canceled" || got.PatchPath == nil || got.Additions != 2 {
		t.Fatalf("adopted: %+v", got)
	}
	// once
	if resp, _ := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch+"\n"), nil); resp.StatusCode != 409 {
		t.Fatalf("a second patch: %d", resp.StatusCode)
	}
	// and its log and result are still refused
	if resp, _ := e.do("POST", stepPath(a, "/logs", "&offset=0"), []byte("x"), nil); resp.StatusCode != 409 {
		t.Fatalf("the log of a canceled run: %d", resp.StatusCode)
	}
	if resp, _ := e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "passed"}); resp.StatusCode != 409 {
		t.Fatalf("the result of a canceled run: %d", resp.StatusCode)
	}
}

func TestPutPatchForACanceledRunAfterARetryIsStale(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	e.k.Must(e.k.F.Cancel(e.k.Ctx, a.TaskID))
	e.k.Must(e.k.F.Retry(e.k.Ctx, a.TaskID))
	if resp, _ := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), nil); resp.StatusCode != 409 {
		t.Fatalf("after a retry: %d", resp.StatusCode)
	}
	if got := e.k.Reload(a.TaskID); got.PatchPath != nil {
		t.Fatal("nothing kept")
	}
}
