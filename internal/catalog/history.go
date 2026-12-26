package catalog

// BackfillVersions appends entries missing from a fresh upstream catalog using
// a previously verified snapshot. Current entries always win for matching IDs.
// Old pair evidence is not copied: the new source must establish support.
func BackfillVersions(current, previous Catalog, previousSnapshotID string) (Catalog, error) {
	if !validHash(previousSnapshotID, 64) || current.SchemaVersion != SchemaVersion || previous.SchemaVersion != SchemaVersion || current.GameID != previous.GameID || current.Provider != previous.Provider {
		return Catalog{}, ErrInvalid
	}
	out := current
	out.GameVersions = append([]GameVersion(nil), current.GameVersions...)
	out.LoaderVersions = append([]LoaderVersion(nil), current.LoaderVersions...)
	out.Compatibility.Pairs = append([]Pair(nil), current.Compatibility.Pairs...)
	games := make(map[string]bool, len(out.GameVersions))
	for _, game := range out.GameVersions {
		games[game.ID] = true
	}
	loaders := make(map[string]bool, len(out.LoaderVersions))
	for _, loader := range out.LoaderVersions {
		loaders[loader.ID] = true
	}
	added := false
	for _, game := range previous.GameVersions {
		if games[game.ID] {
			continue
		}
		if game.HistoricalSourceSnapshotID == "" {
			game.HistoricalSourceSnapshotID = previousSnapshotID
		} else if !validHash(game.HistoricalSourceSnapshotID, 64) {
			return Catalog{}, ErrInvalid
		}
		out.GameVersions = append(out.GameVersions, game)
		games[game.ID] = true
		added = true
	}
	for _, loader := range previous.LoaderVersions {
		if loaders[loader.ID] {
			continue
		}
		if loader.HistoricalSourceSnapshotID == "" {
			loader.HistoricalSourceSnapshotID = previousSnapshotID
		} else if !validHash(loader.HistoricalSourceSnapshotID, 64) {
			return Catalog{}, ErrInvalid
		}
		out.LoaderVersions = append(out.LoaderVersions, loader)
		loaders[loader.ID] = true
		added = true
	}
	if len(out.GameVersions) > 100000 || len(out.LoaderVersions) > 100000 {
		return Catalog{}, ErrInvalid
	}
	if added && out.Compatibility.Status == "known" {
		out.Compatibility.Status = "partial"
	}
	if added && out.Provider == "bedrock-server" {
		out.Coverage = "observed_history"
	}
	return out, nil
}
