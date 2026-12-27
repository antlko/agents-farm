// Command farm-llm is the Agent Farm LLM node (the model machine program): it
// reports the models (and memory, where the server says it) of the local model
// server on this machine (Strata, Ollama or any OpenAI-compatible server) and, for
// Strata and Ollama, loads and unloads a model. All
// logic lives in internal/llmnode. Built for windows/amd64; the code is OS-neutral.
package main

import (
	"os"

	"agent-farm/internal/llmnode"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	os.Exit(llmnode.Execute(version, os.Args[1:], llmnode.DefaultEnv(os.Stdout, os.Stderr)))
}
