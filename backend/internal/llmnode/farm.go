package llmnode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agent-farm/internal/protocol"
)

// APIError is an error the farm answered with.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("the farm answered %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("the farm answered %d %s", e.Status, e.Code)
}

// Farm is the client of the LLM node API.
type Farm struct {
	Base    string
	Key     string
	Version string
	HTTP    *http.Client
}

// NewFarm returns a client; base has no trailing slash.
func NewFarm(base, key, version string) *Farm {
	return &Farm{Base: strings.TrimRight(base, "/"), Key: key, Version: version, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (f *Farm) post(ctx context.Context, path string, auth bool, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.Base+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "farm-llm/"+f.Version)
	if auth {
		req.Header.Set("Authorization", "Bearer "+f.Key)
	}
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		var eb protocol.ErrorBody
		if json.Unmarshal(body, &eb) == nil && eb.Error != "" {
			return &APIError{Status: resp.StatusCode, Code: eb.Error, Message: clean(eb.Message, 300)}
		}
		return &APIError{Status: resp.StatusCode, Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: clean(string(body), 200)}
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("the farm sent an answer farm-llm cannot read (%v). Check that the farm and farm-llm versions match", err)
		}
	}
	return nil
}

// Register exchanges the one-time token for a node key. Never retried: the token works once.
func (f *Farm) Register(ctx context.Context, rq protocol.LLMRegisterRequest) (protocol.LLMRegisterResponse, error) {
	var out protocol.LLMRegisterResponse
	err := f.post(ctx, protocol.PathLLMRegister, false, rq, &out)
	return out, err
}

// Report sends one report and returns the command to run, if any.
func (f *Farm) Report(ctx context.Context, rq protocol.LLMReportRequest) (protocol.LLMReportResponse, error) {
	var out protocol.LLMReportResponse
	err := f.post(ctx, protocol.PathLLMReport, true, protocol.EnsureLLMReport(rq), &out)
	return out, err
}
