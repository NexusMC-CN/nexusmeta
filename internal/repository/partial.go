package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
)

type PartialResult struct {
	Index    Index    `json:"index"`
	Updated  []string `json:"updated"`
	Retained []string `json:"retained"`
	Missing  []string `json:"missing"`
	Failed   []string `json:"failed"`
}

type storedProvider struct {
	bundle catalog.Bundle
	status ProviderStatus
}

func sourceTime(bundle catalog.Bundle) time.Time {
	var oldest time.Time
	for _, source := range bundle.Sources {
		if oldest.IsZero() || source.FetchedAt.Before(oldest) {
			oldest = source.FetchedAt
		}
	}
	return oldest
}
func timePointer(value time.Time) *time.Time { return &value }

func historical(bundle catalog.Bundle) bool {
	for _, version := range bundle.Catalog.GameVersions {
		if version.HistoricalSourceSnapshotID != "" {
			return true
		}
	}
	for _, version := range bundle.Catalog.LoaderVersions {
		if version.HistoricalSourceSnapshotID != "" {
			return true
		}
	}
	return false
}

func inheritProviderStatuses(statuses []ProviderStatus, snapshotID string) []ProviderStatus {
	out := append([]ProviderStatus(nil), statuses...)
	for i := range out {
		if out[i].OriginSnapshotID == "" && out[i].State != "missing" {
			out[i].OriginSnapshotID = snapshotID
		}
	}
	return out
}

// loadProviders verifies the entire current snapshot before using any retained catalog.
func (s *Store) loadProviders(ctx context.Context) (map[string]storedProvider, []ProviderStatus, string, error) {
	idx, err := s.latestContext(ctx)
	if errors.Is(err, ErrNotReady) {
		return map[string]storedProvider{}, nil, "", nil
	}
	if err != nil {
		return nil, nil, "", err
	}
	manifest, _, err := s.manifestContext(ctx, idx.SnapshotID)
	if err != nil {
		return nil, nil, "", err
	}
	statusByProvider := map[string]ProviderStatus{}
	for _, status := range inheritProviderStatuses(manifest.Providers, idx.SnapshotID) {
		statusByProvider[status.Provider] = status
	}
	out := map[string]storedProvider{}
	for _, f := range manifest.Files {
		if !strings.HasPrefix(f.Path, "catalogs/") || f.Source != nil {
			continue
		}
		provider := strings.TrimSuffix(strings.TrimPrefix(f.Path, "catalogs/"), ".json")
		if provider != f.Provider || !strings.HasSuffix(f.Path, ".json") {
			return nil, nil, "", errors.New("invalid retained provider catalog")
		}
		body, err := s.readContext(ctx, "v1/snapshots/"+idx.SnapshotID+"/"+f.Path)
		if err != nil {
			return nil, nil, "", err
		}
		var c catalog.Catalog
		if err = json.Unmarshal(body, &c); err != nil || c.Provider != provider {
			return nil, nil, "", errors.New("invalid retained provider catalog")
		}
		if _, exists := out[provider]; exists {
			return nil, nil, "", errors.New("duplicate retained provider catalog")
		}
		status := statusByProvider[provider]
		if status.Provider == "" {
			status = ProviderStatus{Provider: provider, OriginSnapshotID: idx.SnapshotID}
		}
		out[provider] = storedProvider{bundle: catalog.Bundle{Catalog: c}, status: status}
	}
	for _, f := range manifest.Files {
		if !strings.HasPrefix(f.Path, "sources/") {
			continue
		}
		entry, ok := out[f.Provider]
		if !ok || f.Source == nil {
			return nil, nil, "", errors.New("source without provider catalog")
		}
		body, err := s.readContext(ctx, "v1/snapshots/"+idx.SnapshotID+"/"+f.Path)
		if err != nil {
			return nil, nil, "", err
		}
		source := *f.Source
		source.Body = body
		entry.bundle.Sources = append(entry.bundle.Sources, source)
		out[f.Provider] = entry
	}
	for provider, entry := range out {
		if err := catalog.Validate(entry.bundle); err != nil {
			return nil, nil, "", fmt.Errorf("invalid retained provider %s: %w", provider, err)
		}
		if entry.status.SourceFetchedAt == nil {
			entry.status.SourceFetchedAt = timePointer(sourceTime(entry.bundle))
		}
		entry.status.Historical = historical(entry.bundle)
		out[provider] = entry
	}
	return out, manifest.Providers, idx.SnapshotID, nil
}

func sortedStoredProviders(entries map[string]storedProvider) ([]catalog.Bundle, []ProviderStatus) {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	bundles := make([]catalog.Bundle, 0, len(keys))
	statuses := make([]ProviderStatus, 0, len(keys))
	for _, key := range keys {
		bundles = append(bundles, entries[key].bundle)
		statuses = append(statuses, entries[key].status)
	}
	return bundles, statuses
}

// SynchronizePartial is an explicit, independent-provider refresh. It never
// changes the all-or-nothing semantics of Synchronize.
func (s *Store) SynchronizePartial(ctx context.Context, providers []string, fetch func(context.Context, string) (catalog.Bundle, error)) (PartialResult, error) {
	result := PartialResult{Updated: []string{}, Retained: []string{}, Missing: []string{}, Failed: []string{}}
	if len(providers) == 0 || fetch == nil {
		return result, errors.New("missing providers or fetcher")
	}
	selected := map[string]bool{}
	for _, provider := range providers {
		if selected[provider] || !validProvider(provider) {
			return result, errors.New("invalid or duplicate provider")
		}
		selected[provider] = true
	}
	unlock, err := s.lock()
	if err != nil {
		return result, err
	}
	defer unlock()
	startedAt := time.Now().UTC()
	previous, previousStatuses, _, err := s.loadProviders(ctx)
	if err != nil {
		return result, err
	}
	for provider, entry := range previous {
		if !selected[provider] {
			entry.status.State = "untouched"
			previous[provider] = entry
		}
	}
	for _, provider := range providers {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		bundle, fetchErr := fetch(ctx, provider)
		if fetchErr == nil && bundle.Catalog.Provider != provider {
			fetchErr = errors.New("provider mismatch")
		}
		if fetchErr == nil {
			fetchErr = catalog.Validate(bundle)
		}
		if fetchErr == nil {
			if old, ok := previous[provider]; ok {
				bundle.Catalog, fetchErr = catalog.BackfillVersions(bundle.Catalog, old.bundle.Catalog, old.status.OriginSnapshotID)
			}
		}
		if fetchErr == nil {
			fetchErr = catalog.Validate(bundle)
		}
		if fetchErr != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			result.Failed = append(result.Failed, provider)
			if old, ok := previous[provider]; ok {
				old.status.State = "retained"
				previous[provider] = old
				result.Retained = append(result.Retained, provider)
			} else {
				result.Missing = append(result.Missing, provider)
			}
			continue
		}
		previous[provider] = storedProvider{bundle: bundle, status: ProviderStatus{Provider: provider, State: "refreshed", SourceFetchedAt: timePointer(sourceTime(bundle)), Historical: historical(bundle)}}
		result.Updated = append(result.Updated, provider)
	}
	if len(result.Updated) == 0 {
		if err := s.recordFailure(time.Now().UTC(), "partial_sync_failed"); err != nil {
			return result, err
		}
		return result, errors.New("all selected providers failed")
	}
	bundles, statuses := sortedStoredProviders(previous)
	for _, status := range previousStatuses {
		if status.State == "missing" && !selected[status.Provider] {
			statuses = append(statuses, status)
		}
	}
	for _, provider := range result.Missing {
		statuses = append(statuses, ProviderStatus{Provider: provider, State: "missing"})
	}
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].Provider < statuses[j].Provider })
	completedAt := time.Now().UTC()
	run := newRefreshRun("sync-partial", startedAt, completedAt, providers, result.Failed)
	result.Index, err = s.publishWithStatuses(ctx, bundles, completedAt, statuses, len(result.Failed) == 0, &run)
	if err != nil {
		return result, errors.Join(err, s.recordFailure(time.Now().UTC(), "partial_sync_failed"))
	}
	if len(result.Failed) > 0 {
		if err = s.recordPartialFailure(ctx, result.Index.SnapshotID); err != nil {
			return result, err
		}
	}
	return result, nil
}

func validProvider(provider string) bool {
	switch provider {
	case "minecraft", "fabric", "quilt", "forge", "neoforge", "bedrock-server", "endstone", "levilamina":
		return true
	}
	return false
}

func (s *Store) recordPartialFailure(ctx context.Context, snapshotID string) error {
	if !idPattern.MatchString(snapshotID) {
		return errors.New("invalid snapshot")
	}
	return s.atomicContext(ctx, "failure.json", encode(failureRecord{Failure: Failure{At: time.Now().UTC(), Code: "partial_sync_failed"}, RecoveredBySnapshot: nil}))
}

func validateProviderStatuses(manifest Manifest) error {
	if len(manifest.Providers) == 0 {
		return nil
	}
	if len(manifest.Providers) > 8 {
		return errors.New("too many provider states")
	}
	seen := map[string]bool{}
	catalogs := map[string]bool{}
	sourceTimes := map[string]time.Time{}
	for _, file := range manifest.Files {
		if strings.HasPrefix(file.Path, "catalogs/") {
			catalogs[file.Provider] = true
		}
		if file.Source != nil {
			stamp := file.Source.FetchedAt
			if stamp.IsZero() {
				return errors.New("provider source time missing")
			}
			if existing := sourceTimes[file.Provider]; existing.IsZero() || stamp.Before(existing) {
				sourceTimes[file.Provider] = stamp
			}
		}
	}
	for _, status := range manifest.Providers {
		if !validProvider(status.Provider) || seen[status.Provider] {
			return errors.New("invalid provider state")
		}
		seen[status.Provider] = true
		if status.OriginSnapshotID != "" && !idPattern.MatchString(status.OriginSnapshotID) {
			return errors.New("invalid provider origin")
		}
		switch status.State {
		case "refreshed", "retained", "untouched":
			if !catalogs[status.Provider] || status.SourceFetchedAt == nil || !status.SourceFetchedAt.Equal(sourceTimes[status.Provider]) {
				return errors.New("provider source time or catalog mismatch")
			}
			if status.State != "refreshed" && status.OriginSnapshotID == "" {
				return errors.New("retained provider origin missing")
			}
		case "missing":
			if catalogs[status.Provider] || status.OriginSnapshotID != "" || status.SourceFetchedAt != nil || status.Historical {
				return errors.New("invalid missing provider state")
			}
		default:
			return errors.New("invalid provider state")
		}
	}
	for provider := range catalogs {
		if !seen[provider] {
			return errors.New("catalog without provider state")
		}
	}
	return nil
}
