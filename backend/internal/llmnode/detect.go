package llmnode

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"agent-farm/internal/protocol"
)

// probe is one place setup looks for a model server.
type probe struct {
	kind string
	port int
}

// scanPlan is the order setup looks in when it is told nothing: Strata's own
// port, Ollama's, then the usual ports of OpenAI-compatible servers (LM Studio
// 1234, llama.cpp 8080, Basalt 9931, vLLM 8000). It is a variable for tests.
var scanPlan = []probe{
	{protocol.HostStrata, DefaultStrataPort},
	{protocol.HostStrata, sourceStrataPort},
	{protocol.HostOllama, DefaultOllamaPort},
	{protocol.HostOpenAI, 1234},
	{protocol.HostOpenAI, 8080},
	{protocol.HostOpenAI, 9931},
	{protocol.HostOpenAI, 8000},
}

// kindOrder is the order of the checks on one port.
var kindOrder = []string{protocol.HostStrata, protocol.HostOllama, protocol.HostOpenAI}

// answers reports whether the kind's own check succeeds at the port. needsKey is
// true when the server answered but wants a key.
func answers(ctx context.Context, kind string, port int) (ok, needsKey bool) {
	switch s := NewHost(kind, port).Snapshot(ctx); s.State {
	case protocol.HostOK:
		return true, false
	case protocol.HostNeedsKey:
		return false, true
	}
	return false, false
}

// detectOn finds the kind of the server on one port (the checks in kindOrder). A
// server that wants a key counts: the user named this port, so it is theirs.
func detectOn(ctx context.Context, port int) (kind string, needsKey bool) {
	key := ""
	for _, k := range kindOrder {
		ok, nk := answers(ctx, k, port)
		if ok {
			return k, false
		}
		if nk && key == "" {
			key = k
		}
	}
	return key, key != ""
}

// scan walks scanPlan (only kinds in only, when given) and returns the first
// server that answers properly.
func scan(ctx context.Context, only string) (probe, bool) {
	for _, p := range scanPlan {
		if only != "" && p.kind != only {
			continue
		}
		if ctx.Err() != nil {
			return probe{}, false
		}
		if ok, _ := answers(ctx, p.kind, p.port); ok {
			return p, true
		}
	}
	return probe{}, false
}

func scanPlanText() string {
	var openai []string
	var parts []string
	for _, p := range scanPlan {
		if p.kind == protocol.HostOpenAI {
			openai = append(openai, strconv.Itoa(p.port))
		} else {
			parts = append(parts, fmt.Sprintf("%s on %d", HostName(p.kind), p.port))
		}
	}
	if len(openai) > 0 {
		parts = append(parts, "OpenAI-compatible servers on "+strings.Join(openai, ", "))
	}
	return strings.Join(parts, ", ")
}

const flagsHint = "Start the model server, or tell setup where it is: --model-app strata|ollama|openai and --model-port N."

// resolveHost decides the kind and the port of the model server from the flags.
// With nothing it scans; with only a port it finds the kind there; with only a
// kind it takes the usual port (an OpenAI-compatible server has none: the usual
// ports are scanned for one). With both it trusts them and looks at nothing.
// It reads from the server only; the farm is not touched.
func resolveHost(ctx context.Context, app string, port int) (string, int, error) {
	switch {
	case app != "" && port != 0:
		return app, port, nil
	case app != "":
		if p := DefaultPort(app); p != 0 {
			return app, p, nil
		}
		if p, ok := scan(ctx, app); ok {
			return app, p.port, nil
		}
		return "", 0, fmt.Errorf("no OpenAI-compatible server answered on this machine (looked on %s). %s Nothing was registered; the token is still good", scanPortsOf(app), flagsHint)
	case port != 0:
		if kind, _ := detectOn(ctx, port); kind != "" {
			return kind, port, nil
		}
		return "", 0, fmt.Errorf("nothing on 127.0.0.1:%d looks like Strata, Ollama or an OpenAI-compatible server (/v1/models). %s Nothing was registered; the token is still good", port, flagsHint)
	}
	if p, ok := scan(ctx, ""); ok {
		return p.kind, p.port, nil
	}
	return "", 0, fmt.Errorf("no model server answered on this machine (looked for %s). %s Nothing was registered; the token is still good", scanPlanText(), flagsHint)
}

func scanPortsOf(kind string) string {
	var ps []string
	for _, p := range scanPlan {
		if p.kind == kind {
			ps = append(ps, strconv.Itoa(p.port))
		}
	}
	return strings.Join(ps, ", ")
}
