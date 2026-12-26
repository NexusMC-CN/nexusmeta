package repository

import (
	"errors"
	"sort"
	"time"
)

// RefreshRun records the last catalog publication attempt included in a snapshot.
// Per-provider source timestamps and origin snapshot IDs remain on ProviderStatus.
type RefreshRun struct {
	Mode              string    `json:"mode"`
	StartedAt         time.Time `json:"startedAt"`
	CompletedAt       time.Time `json:"completedAt"`
	SelectedProviders []string  `json:"selectedProviders"`
	FailedProviders   []string  `json:"failedProviders,omitempty"`
}

func newRefreshRun(mode string, startedAt, completedAt time.Time, selected, failed []string) RefreshRun {
	run := RefreshRun{Mode: mode, StartedAt: startedAt.UTC(), CompletedAt: completedAt.UTC(), SelectedProviders: append([]string{}, selected...), FailedProviders: append([]string(nil), failed...)}
	sort.Strings(run.SelectedProviders)
	sort.Strings(run.FailedProviders)
	return run
}

func validateRefreshRun(manifest Manifest) error {
	run := manifest.CatalogRefresh
	if run == nil {
		return nil
	} // Older immutable snapshots did not contain run records.
	switch run.Mode {
	case "publish", "sync", "sync-partial":
	default:
		return errors.New("invalid refresh mode")
	}
	if run.StartedAt.IsZero() || run.CompletedAt.IsZero() || run.CompletedAt.Before(run.StartedAt) || run.CompletedAt.After(manifest.CreatedAt) || len(run.SelectedProviders) == 0 || len(run.SelectedProviders) > 8 {
		return errors.New("invalid refresh run time or selection")
	}
	selected := map[string]bool{}
	for i, provider := range run.SelectedProviders {
		if !validProvider(provider) || selected[provider] || (i > 0 && run.SelectedProviders[i-1] > provider) {
			return errors.New("invalid selected provider")
		}
		selected[provider] = true
	}
	failed := map[string]bool{}
	for i, provider := range run.FailedProviders {
		if !selected[provider] || failed[provider] || (i > 0 && run.FailedProviders[i-1] > provider) {
			return errors.New("invalid failed provider")
		}
		failed[provider] = true
	}
	if run.Mode != "sync-partial" && len(failed) != 0 {
		return errors.New("failed provider in full publication")
	}
	states := map[string]string{}
	for _, status := range manifest.Providers {
		states[status.Provider] = status.State
	}
	for provider := range selected {
		state := states[provider]
		if failed[provider] {
			if state != "retained" && state != "missing" {
				return errors.New("failed provider state mismatch")
			}
		} else if state != "refreshed" {
			return errors.New("refreshed provider state mismatch")
		}
	}
	for _, status := range manifest.Providers {
		if status.State == "refreshed" && !selected[status.Provider] {
			return errors.New("unselected provider marked refreshed")
		}
	}
	return nil
}
