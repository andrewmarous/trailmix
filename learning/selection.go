package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/andrewmarous/trailmix/config"
	"github.com/andrewmarous/trailmix/retrieval"
	"github.com/andrewmarous/trailmix/vault"
)

// Hits per query, not per batch: a session that covers more ground asks more
// queries and so receives more notes.
const reviewQueryHits = 8

// shortcut: only the start of a long message is searched; split messages if
// lessons buried in long prompts miss their notes. Keeps queries within the
// embedding model's token limit.
const reviewQueryBytes = 1500

const reviewQueryPaths = 20

// selectNotes returns the notes relevant to a batch, the maps that link to them,
// and every note in the vault. Hybrid failures fall back to BM25 and are recorded.
func selectNotes(ctx context.Context, c config.Config, status *JobStatus, packets []Packet) (selected, all map[string]string, err error) {
	v, err := vault.Open(c.Vault.Path)
	if err != nil {
		return nil, nil, err
	}
	queries := reviewQueries(packets)
	var reports []retrieval.SearchReport
	if status.RetrievalFallback == "" {
		reports, err = searchFresh(ctx, v, c.Retrieval, "hybrid", queries)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			status.RetrievalFallback = err.Error()
		}
	}
	if status.RetrievalFallback != "" {
		if reports, err = searchFresh(ctx, v, c.Retrieval, "text", queries); err != nil {
			return nil, nil, fmt.Errorf("select notes for review: %w", err)
		}
	}
	if all, err = collectNotes(c.Vault.Path, math.MaxInt); err != nil {
		return nil, nil, err
	}
	selected = map[string]string{}
	for _, report := range reports {
		for _, hit := range report.Results {
			if body, ok := all[hit.Path]; ok && !strings.HasPrefix(hit.Path, "navigation/") {
				selected[hit.Path] = body
			}
		}
	}
	maps := map[string]string{}
	for path, body := range all {
		if !strings.HasPrefix(path, "navigation/") || path == navigationRecent {
			continue
		}
		for _, link := range vault.ParseLinks(body) {
			target := link.Target
			if filepath.Ext(target) == "" {
				target += ".md"
			}
			if _, ok := selected[target]; ok {
				maps[path] = body
				break
			}
		}
	}
	for path, body := range maps {
		selected[path] = body
	}
	return selected, all, nil
}

// searchFresh refreshes the index first, so a batch can find notes that earlier
// batches in the same job published.
func searchFresh(ctx context.Context, v *vault.Vault, settings config.Retrieval, mode string, queries []string) ([]retrieval.SearchReport, error) {
	settings.Mode = mode
	runtime, err := retrieval.RuntimeFor(settings)
	if err != nil {
		return nil, err
	}
	index, err := retrieval.IndexConfigured(ctx, v, settings)
	if err != nil {
		return nil, err
	}
	return retrieval.SearchEach(ctx, v, retrieval.SearchOptions{Database: index.Database, Mode: mode, Limit: reviewQueryHits, Runtime: runtime}, queries)
}

var (
	reviewPath    = regexp.MustCompile(`[\w.~-]*/[\w./-]+\.\w{1,5}`)
	jsonSeparator = strings.NewReplacer(`\n`, " ", `\t`, " ", `\r`, " ")
)

// reviewQueries returns one query per session, naming its repository and the
// files its pending turns mention, and one query per pending user message.
func reviewQueries(packets []Packet) []string {
	queries := []string{}
	seen := map[string]bool{}
	add := func(query string) {
		if len(query) > reviewQueryBytes {
			query = query[:reviewQueryBytes]
		}
		query = strings.TrimSpace(strings.ToValidUTF8(query, ""))
		if query != "" && !seen[query] {
			seen[query] = true
			queries = append(queries, query)
		}
	}
	for _, p := range packets {
		var work []string
		if p.CWD != "" {
			work = append(work, filepath.Base(p.CWD))
		}
		for _, turn := range p.Turns {
			for _, event := range turn.Events {
				for _, path := range reviewPath.FindAllString(jsonSeparator.Replace(string(event.Content)), -1) {
					if len(work) <= reviewQueryPaths && !slices.Contains(work, path) {
						work = append(work, path)
					}
				}
			}
		}
		add(strings.Join(work, " "))
		for _, turn := range p.Turns {
			for _, event := range turn.Events {
				if event.Role == "user" {
					add(eventText(event.Content))
				}
			}
		}
	}
	return queries
}

// eventText reads message content that is either a string or a list of text blocks.
func eventText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	parts := []string{}
	for _, block := range blocks {
		parts = append(parts, block.Text)
	}
	return strings.Join(parts, "\n")
}
