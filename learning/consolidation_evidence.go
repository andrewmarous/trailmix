package learning

import (
	"fmt"
	"slices"
	"strings"
)

func verifyEvidenceHashes(r *Registry, hashes map[string]string) error {
	read := evidenceReader(r)
	for uri, hash := range hashes {
		ref, err := parseCitation(uri)
		if err != nil {
			return err
		}
		turns, err := read(ref)
		if err != nil {
			return err
		}
		if evidenceHash(turns) != hash {
			return fmt.Errorf("consolidation evidence changed: %s", uri)
		}
	}
	return nil
}

func citationSet(refs []sessionCitation) map[string]bool {
	set := map[string]bool{}
	for _, ref := range refs {
		for _, n := range ref.Turns {
			set[evidenceURI(ref.SessionID, []int{n})] = true
		}
	}
	return set
}

// A merge may move provenance to another changed note, but cannot silently
// remove it. Legacy prose can be replaced with equivalent machine citations.
func preserveConsolidationCitations(changes []Change, notes map[string]string) error {
	var old, newRefs []sessionCitation
	for _, ch := range changes {
		refs, err := markdownCitations(notes[ch.Path])
		if err != nil {
			return err
		}
		old = append(old, refs...)
		old = append(old, legacyCitations(notes[ch.Path])...)
		refs, err = markdownCitations(ch.Content)
		if err != nil {
			return err
		}
		newRefs = append(newRefs, refs...)
	}
	present := citationSet(newRefs)
	for uri := range citationSet(old) {
		if !present[uri] {
			return fmt.Errorf("consolidation drops provenance: %s", uri)
		}
	}
	return nil
}

func validateConsolidationEvidence(changes []Change, notes map[string]string, hashes map[string]string) error {
	var available, previous []sessionCitation
	for uri := range hashes {
		ref, err := parseCitation(uri)
		if err != nil {
			return err
		}
		available = append(available, ref)
	}
	for _, ch := range changes {
		refs, err := markdownCitations(notes[ch.Path])
		if err != nil {
			return err
		}
		previous = append(previous, refs...)
		previous = append(previous, legacyCitations(notes[ch.Path])...)
	}
	supplied, carried := citationSet(available), citationSet(previous)
	for _, ch := range changes {
		refs, err := markdownCitations(ch.Content)
		if err != nil {
			return err
		}
		present := citationSet(refs)
		for uri := range present {
			if !supplied[uri] && !carried[uri] {
				return fmt.Errorf("%s: new citation was not supplied: %s", ch.Path, uri)
			}
		}
		for _, e := range ch.Evidence {
			if e.SessionID == "" {
				continue
			}
			uri := evidenceURI(e.SessionID, []int{e.Turn})
			if !present[uri] || !supplied[uri] {
				return fmt.Errorf("%s: supporting evidence must be supplied and cited: %s", ch.Path, uri)
			}
		}
	}
	return nil
}

// Models often drop the harness prefix from structured evidence that they cite
// correctly in Markdown. Restore it only when one cited session matches the ID
// and turn; validation rejects everything else.
func qualifyEvidence(changes []Change) {
	for _, ch := range changes {
		refs, err := markdownCitations(ch.Content)
		if err != nil {
			continue // Validation reports malformed citations.
		}
		for i, e := range ch.Evidence {
			if e.SessionID == "" || strings.Contains(e.SessionID, "/") {
				continue
			}
			matches := map[string]bool{}
			for _, ref := range refs {
				if strings.HasSuffix(ref.SessionID, "/"+e.SessionID) && slices.Contains(ref.Turns, e.Turn) {
					matches[ref.SessionID] = true
				}
			}
			if len(matches) != 1 {
				continue
			}
			for id := range matches {
				ch.Evidence[i].SessionID = id
			}
		}
	}
}
