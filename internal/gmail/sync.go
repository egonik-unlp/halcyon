package gmail

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"halcyon/internal/store"
)

// SyncResult is what a filter sync did to one inbox.
type SyncResult struct {
	Inbox          string   `json:"inbox"`
	Hash           string   `json:"hash"`
	UpToDate       bool     `json:"upToDate"`
	LabelsCreated  []string `json:"labelsCreated"`
	FiltersDeleted int      `json:"filtersDeleted"`
	FiltersCreated int      `json:"filtersCreated"`
}

const labelParent = "Job Search"

// Sync puts the current "Job Search" filter set into an inbox through the settings API (email-sweep
// "Company registry and filters"): it creates missing labels, replaces only the filters whose action
// applies a Job Search label, and records the set's hash on the inbox. With the hash already there it
// does nothing unless forced. Without the settings scope, the XML export is the fallback.
func Sync(ctx context.Context, s *store.Store, actor store.Actor, api *API, inbox string, force bool) (*SyncResult, error) {
	reg, err := LoadRegistry(s.R())
	if err != nil {
		return nil, err
	}
	filters := BuildFilters(reg)
	res := &SyncResult{Inbox: inbox, Hash: FiltersHash(FiltersXML(filters)), LabelsCreated: []string{}}
	if reg.Imported[inbox] == res.Hash && !force {
		res.UpToDate = true
		return res, nil
	}
	labels, err := api.Labels(ctx)
	if err != nil {
		return nil, scopeHint(err)
	}
	ids := map[string]string{}
	for _, l := range labels {
		ids[l.Name] = l.ID
	}
	for _, name := range append([]string{labelParent}, LabelNames()...) {
		if ids[name] != "" {
			continue
		}
		l, err := api.CreateLabel(ctx, name)
		if err != nil {
			return nil, scopeHint(err)
		}
		ids[name] = l.ID
		res.LabelsCreated = append(res.LabelsCreated, name)
	}
	jobLabels := []string{ids[Labels.Applications], ids[Labels.Rejections], ids[Labels.Action]}
	existing, err := api.Filters(ctx)
	if err != nil {
		return nil, scopeHint(err)
	}
	for _, f := range existing {
		if slices.ContainsFunc(f.Action.AddLabelIDs, func(id string) bool { return slices.Contains(jobLabels, id) }) {
			if err := api.DeleteFilter(ctx, f.ID); err != nil {
				return nil, scopeHint(err)
			}
			res.FiltersDeleted++
		}
	}
	for _, f := range filters {
		var af APIFilter
		af.Criteria.From, af.Criteria.Subject, af.Criteria.Query = f.From, f.Subject, f.HasTheWord
		af.Action.AddLabelIDs = []string{ids[f.Label]}
		if f.Important {
			af.Action.AddLabelIDs = append(af.Action.AddLabelIDs, "IMPORTANT")
		}
		if err := api.CreateFilter(ctx, af); err != nil {
			return nil, scopeHint(fmt.Errorf("creating filter %d of %d (the inbox is now partly synced; run sync again): %w", res.FiltersCreated+1, len(filters), err))
		}
		res.FiltersCreated++
	}
	err = s.Write(ctx, actor, "gmail sync", func(tx *store.Tx) error {
		tx.Detail("%s: %d filters (hash %s)", inbox, res.FiltersCreated, res.Hash)
		return MarkSynced(tx, inbox, res.Hash)
	})
	return res, err
}

func scopeHint(err error) error {
	var ae *Error
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
		return fmt.Errorf("%w (the labels or settings scope was not granted: authorize again, or import `halcyon gmail filters --xml FILE` by hand and run `halcyon gmail imported`)", err)
	}
	return err
}
