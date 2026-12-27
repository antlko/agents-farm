package store

import (
	"encoding/json"
	"time"

	"agent-farm/internal/protocol"
)

// WorkerInfo is the content of workers.info: the last hello plus what the
// server added (arrival time, and per-profile "available at" instants).
type WorkerInfo struct {
	protocol.HelloRequest
	HelloAt     time.Time            `json:"hello_at"`
	AvailableAt map[string]time.Time `json:"available_at"`
}

// ProblemRec is a node problem with the server-set `since`.
type ProblemRec struct {
	protocol.Problem
	Since time.Time `json:"since"`
}

// ParseInfo decodes workers.info; a worker that has not said hello yet has
// zero slots and no profiles.
func ParseInfo(b []byte) WorkerInfo {
	var i WorkerInfo
	_ = json.Unmarshal(b, &i)
	if i.AvailableAt == nil {
		i.AvailableAt = map[string]time.Time{}
	}
	return i
}

// Marshal encodes the info for storage.
func (i WorkerInfo) Marshal() []byte {
	if i.Capabilities == nil {
		i.Capabilities = []string{}
	}
	if i.Profiles == nil {
		i.Profiles = []protocol.Profile{}
	}
	b, _ := json.Marshal(i)
	return b
}

// ParseHeartbeat decodes workers.heartbeat.
func ParseHeartbeat(b []byte) protocol.HeartbeatRequest {
	var h protocol.HeartbeatRequest
	_ = json.Unmarshal(b, &h)
	return h
}

// ParseProblems decodes workers.problems.
func ParseProblems(b []byte) []ProblemRec {
	var p []ProblemRec
	_ = json.Unmarshal(b, &p)
	if p == nil {
		p = []ProblemRec{}
	}
	return p
}
