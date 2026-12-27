package runner

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/container"
)

// The worker follows a step's output with `docker logs --follow` while Docker
// rotates the container log (50 MB, two files). The reader must keep going
// across the rotation and see the last line.
func TestLogReaderSurvivesRotation(t *testing.T) {
	needDocker(t)
	d := &container.Docker{}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	name := fmt.Sprintf("farm-test-logrot-%d", time.Now().UnixNano())
	// about 240 MB of output, enough for several rotations, then a marker
	script := `i=0; while [ $i -lt 240 ]; do head -c 1000000 /dev/zero | tr '\0' 'a' | fold -w 200; i=$((i+1)); done; echo; echo LAST-LINE-MARKER`
	id, err := d.Start(ctx, container.RunSpec{Name: name, Image: testImage(), Entrypoint: "sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Remove(context.Background(), id) }()
	ls, err := d.Logs(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	br := bufio.NewReaderSize(ls.R, 64<<10)
	var total int64
	last := ""
	for {
		line, err := br.ReadString('\n')
		total += int64(len(line))
		if s := strings.TrimSpace(line); s != "" {
			last = s
		}
		if err != nil {
			break
		}
	}
	_ = ls.Wait()
	if last != "LAST-LINE-MARKER" {
		t.Fatalf("the reader stopped early: last line %q after %d bytes", last, total)
	}
	if total < 100<<20 {
		t.Fatalf("only %d bytes were read; the container wrote about 240 MB", total)
	}
}
