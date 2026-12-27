package cli

import (
	"context"
	"time"

	"agent-farm/internal/node/doctor"
	"agent-farm/internal/protocol"
)

// helloFor builds the hello request for this machine (used by doctor and setup):
// the worker's own slot setting (0 = auto), like the daemon sends it. The second
// result computes the number for a farm that does not decide the slots itself.
func (a *app) helloFor(ctx context.Context, s *session) (protocol.HelloRequest, func() int) {
	slots, cpus, mem := 1, 0, 0
	local := func() int { return slots }
	if info, err := a.env.Docker.Info(ctx); err == nil {
		sc, sm := doctor.SlotSize(s.st)
		slots = doctor.Slots(s.cfg, info, sc, sm)
		cpus, mem = info.NCPU, info.MemTotalMB()
	}
	browser := false
	if s.cfg.Runner.Browser {
		ok, err := a.env.Docker.ImageExists(ctx, doctor.BrowserImage(s.cfg))
		browser = err == nil && ok
	}
	return doctor.HelloRequest(s.cfg, s.paths, s.st, a.env.Version, int(s.cfg.Slots), cpus, mem, browser, time.Now()), local
}
