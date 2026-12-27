package llmnode

import (
	"context"
	"encoding/json"
	"errors"

	"agent-farm/internal/protocol"
)

// OpenAIHost reads any OpenAI-compatible server (LM Studio, llama.cpp, vLLM,
// Basalt and others) at 127.0.0.1:port with one call, GET /v1/models. What the
// server lists is what it serves: every listed id is a model that is loaded for
// the farm's purpose (it can answer a worker). There is no installed list, no
// memory, no load and no unload; farm-llm sends no key.
type OpenAIHost struct{ *client }

// NewOpenAI returns a host reader for an OpenAI-compatible server on a loopback port.
func NewOpenAI(port int) *OpenAIHost {
	return &OpenAIHost{newClient("The model server", port, hostTimeout)}
}

func (o *OpenAIHost) Kind() string { return protocol.HostOpenAI }

func (o *OpenAIHost) Snapshot(ctx context.Context) Snapshot {
	body, state := o.fetch(ctx, "/v1/models", maxNativeBytes)
	if state != "" {
		return Snapshot{State: state}
	}
	s, ok := parseOpenAIModels(body)
	if !ok {
		return Snapshot{State: protocol.HostUnexpected}
	}
	setEfforts(&s, func(string) []string { return []string{} }) // the farm offers no effort here
	s.State = protocol.HostOK
	return s
}

var errCannot = errors.New("this kind of model server cannot load or unload models from here")

func (o *OpenAIHost) Load(context.Context, string, bool, int, Snapshot) (string, error) {
	return "", errCannot
}
func (o *OpenAIHost) Unload(context.Context, string) (string, error) { return "", errCannot }
func (o *OpenAIHost) UsableInstance(string) bool                     { return false }

// parseOpenAIModels reads {"data":[{"id":...}]}. The data array is required; a
// list with entries must yield at least one usable id.
func parseOpenAIModels(b []byte) (Snapshot, bool) {
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return Snapshot{}, false
	}
	var list []json.RawMessage
	if json.Unmarshal(top["data"], &list) != nil || list == nil {
		return Snapshot{}, false
	}
	s := Snapshot{Loaded: []protocol.LLMLoaded{}, Installed: []protocol.LLMInstalled{}, readyIDs: map[string]bool{}}
	for _, r := range list {
		var o map[string]json.RawMessage
		if json.Unmarshal(r, &o) != nil || o == nil {
			return Snapshot{}, false
		}
		id := strField(o, "id")
		if id == "" || s.readyIDs[id] {
			continue
		}
		s.readyIDs[id] = true
		s.instances = append(s.instances, instanceRef{model: id, id: id, api: id, status: StatusReady})
		if len(s.Loaded) < protocol.MaxLLMModels {
			s.Loaded = append(s.Loaded, protocol.LLMLoaded{Model: id, APIModelID: id, Status: StatusReady})
		}
	}
	if len(list) > 0 && len(s.instances) == 0 {
		return Snapshot{}, false
	}
	return s, true
}
