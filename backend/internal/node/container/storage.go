package container

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-farm/internal/protocol"
)

// What the dashboard's "Disk" card needs from Docker (protocol revision 13): sizes of
// containers, images and the build cache, and the commands that remove them. Nothing
// here runs in a heartbeat or a step.

// ParseSize reads a size as Docker prints it ("0B", "12.3kB (virtual 72MB)", "20.88GB",
// "1.788GB (100%)") in decimal units; a binary suffix (KiB, MiB, ...) is read in powers of
// 1024. Only the first word counts. A text that is no size gives 0.
func ParseSize(s string) int64 {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) == 0 {
		return 0
	}
	w := f[0]
	i := 0
	for i < len(w) && (w[i] >= '0' && w[i] <= '9' || w[i] == '.') {
		i++
	}
	n, err := strconv.ParseFloat(w[:i], 64)
	if err != nil || n < 0 {
		return 0
	}
	mult := map[string]float64{"": 1, "b": 1, "kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, "pb": 1e15,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40, "pib": 1 << 50}
	m, ok := mult[strings.ToLower(w[i:])]
	if !ok {
		return 0
	}
	v := n * m
	if v > 1<<50 {
		return 1 << 50
	}
	return int64(v)
}

// IsDaemonDown reports whether err says Docker itself did not answer (as opposed to
// Docker refusing one command). A clear that meets it is tried again later.
func IsDaemonDown(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotInstalled) || errors.Is(err, ErrDown) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "cannot connect to the docker daemon") || strings.Contains(m, "is the docker daemon running") ||
		strings.Contains(m, "error during connect") || strings.Contains(m, "signal: killed")
}

// ContainerBytes maps the id of every container labelled with home to the size of its
// writable layer (docker ps --size).
func (d *Docker) ContainerBytes(ctx context.Context, home string) (map[string]int64, error) {
	s, err := d.out(ctx, "ps", "-a", "--size", "--filter", "label="+protocol.LabelHome+"="+home, "--format", "{{.ID}}|{{.Size}}")
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, ln := range strings.Split(s, "\n") {
		id, size, ok := strings.Cut(strings.TrimSpace(ln), "|")
		if ok && id != "" {
			out[id] = ParseSize(size)
		}
	}
	return out, nil
}

// ImageBytes is the size of an image (0 and a "no such" error when it is gone).
func (d *Docker) ImageBytes(ctx context.Context, image string) (int64, error) {
	s, err := d.out(ctx, "image", "inspect", "--format", "{{.Size}}", image)
	if err != nil {
		return 0, err
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return max(n, 0), nil
}

// DanglingRunnerImages lists the ids of untagged images the farm built (label
// farm.image=runner): what a build leaves when its tag moves on.
func (d *Docker) DanglingRunnerImages(ctx context.Context) ([]string, error) {
	s, err := d.out(ctx, "images", "--filter", "dangling=true", "--filter", "label=farm.image=runner", "--no-trunc", "--format", "{{.ID}}")
	if err != nil || s == "" {
		return nil, err
	}
	return strings.Split(s, "\n"), nil
}

// ImagesInUse lists what the containers on the machine (any, running or not) were made
// from, as Docker prints it: a reference or an image id.
func (d *Docker) ImagesInUse(ctx context.Context) ([]string, error) {
	s, err := d.out(ctx, "ps", "-a", "--no-trunc", "--format", "{{.Image}}")
	if err != nil || s == "" {
		return nil, err
	}
	return strings.Split(s, "\n"), nil
}

// RemoveImageSafe deletes an image without -f: Docker refuses one that a container uses.
func (d *Docker) RemoveImageSafe(ctx context.Context, image string) error {
	_, err := d.out(ctx, "image", "rm", image)
	return err
}

// BuildCache is the size and the number of records of Docker's build cache, from the
// "Build Cache" row of docker system df (the column Reclaimable). The cache belongs to
// the whole machine, not only to the farm. It can take a while: call it rarely.
func (d *Docker) BuildCache(ctx context.Context) (bytes, count int64, err error) {
	s, err := d.out(ctx, "system", "df", "--format", "{{json .}}")
	if err != nil {
		return 0, 0, err
	}
	for _, ln := range strings.Split(s, "\n") {
		var row struct {
			Type        string `json:"Type"`
			TotalCount  string `json:"TotalCount"`
			Reclaimable string `json:"Reclaimable"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(ln)), &row) != nil || !strings.EqualFold(row.Type, "Build Cache") {
			continue
		}
		c, _ := strconv.ParseInt(strings.TrimSpace(row.TotalCount), 10, 64)
		return ParseSize(row.Reclaimable), max(c, 0), nil
	}
	return 0, 0, errors.New("docker system df has no Build Cache row")
}

// BuilderPrune removes all of Docker's build cache (docker builder prune -a -f).
func (d *Docker) BuilderPrune(ctx context.Context) error {
	_, err := d.out(ctx, "builder", "prune", "-a", "-f")
	return err
}

// Image holds: an image a step is about to use must not be removed by a clear. A step
// holds the images of its services from before it asks Docker whether they exist until
// its containers are made (after which Docker itself refuses to remove them). A hold
// ends by itself after imageHoldFor, so a step that died in between leaks nothing.
const imageHoldFor = 30 * time.Minute

var imageHolds = struct {
	mu  sync.Mutex
	end map[string]time.Time
	now func() time.Time
}{end: map[string]time.Time{}, now: time.Now}

// HoldImage marks an image as about to be used for half an hour.
func HoldImage(ref string) {
	imageHolds.mu.Lock()
	defer imageHolds.mu.Unlock()
	imageHolds.end[ref] = imageHolds.now().Add(imageHoldFor)
}

// ImageHeld reports whether a step holds the image.
func ImageHeld(ref string) bool {
	imageHolds.mu.Lock()
	defer imageHolds.mu.Unlock()
	t, ok := imageHolds.end[ref]
	if ok && !imageHolds.now().Before(t) {
		delete(imageHolds.end, ref)
		return false
	}
	return ok
}
