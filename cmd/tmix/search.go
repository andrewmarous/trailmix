package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/andrewmarous/trailmix/config"
	"github.com/andrewmarous/trailmix/retrieval"
	"github.com/andrewmarous/trailmix/vault"
)

func runSearch(ctx context.Context, v *vault.Vault, c config.Retrieval, query string, limit int, jsonOutput bool, out, diagnostics io.Writer) error {
	database, err := retrieval.DatabasePath(v, c.StateDir)
	if err != nil {
		return err
	}
	runtime, err := retrieval.RuntimeFor(c)
	if err != nil {
		return err
	}
	report, err := retrieval.Search(ctx, v, retrieval.SearchOptions{Database: database, Mode: c.Mode, Query: query, Limit: limit, Runtime: runtime})
	if err != nil {
		return err
	}
	for _, warning := range report.Warnings {
		if _, err = fmt.Fprintln(diagnostics, "tmix: warning:", warning); err != nil {
			return err
		}
	}
	if jsonOutput {
		return json.NewEncoder(out).Encode(report.Results)
	}
	for _, r := range report.Results {
		if _, err = fmt.Fprintf(out, "%s:%d: %s\n", r.Path, r.Line, r.Snippet); err != nil {
			return err
		}
	}
	return nil
}
