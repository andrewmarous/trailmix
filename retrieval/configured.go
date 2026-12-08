package retrieval

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/andrewmarous/trailmix/config"
	"github.com/andrewmarous/trailmix/vault"
)

// DatabasePath returns the index file for a vault. An empty state directory
// selects the machine cache, scoped to the vault root.
func DatabasePath(v *vault.Vault, state string) (string, error) {
	if state == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		state = filepath.Join(cache, "trailmix", "retrieval", fmt.Sprintf("%x", sha256.Sum256([]byte(v.Root))))
	}
	return filepath.Join(state, "index.sqlite"), nil
}

// RuntimeFor resolves the embedding runtime that the configured mode needs.
func RuntimeFor(c config.Retrieval) (LlamaConfig, error) {
	if c.Mode != "text" && c.Mode != "hybrid" {
		return LlamaConfig{}, fmt.Errorf("retrieval.mode must be hybrid or text")
	}
	if c.Mode == "text" {
		return LlamaConfig{}, nil
	}
	if c.Model == "" {
		return LlamaConfig{}, fmt.Errorf("hybrid retrieval requires retrieval.model (installed Qwen3-Embedding-0.6B GGUF); set retrieval.mode = \"text\" for BM25 without a model")
	}
	executable, err := exec.LookPath(c.Runtime)
	if err != nil {
		return LlamaConfig{}, fmt.Errorf("embedding runtime: %w", err)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return LlamaConfig{}, err
	}
	return LlamaConfig{Executable: executable, Model: c.Model}, nil
}

// IndexConfigured rebuilds the index for a vault with the configured retrieval
// settings. Unchanged passages reuse cached embeddings.
func IndexConfigured(ctx context.Context, v *vault.Vault, c config.Retrieval) (IndexReport, error) {
	runtime, err := RuntimeFor(c)
	if err != nil {
		return IndexReport{}, err
	}
	database, err := DatabasePath(v, c.StateDir)
	if err != nil {
		return IndexReport{}, err
	}
	return Index(ctx, v, IndexOptions{Mode: c.Mode, Database: database, Runtime: runtime})
}
