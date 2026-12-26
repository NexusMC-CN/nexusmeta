// Package catalog defines the versioned public metadata vocabulary.
package catalog

import "time"

const SchemaVersion = 1
const GameID = "minecraft-java"
const BedrockGameID = "minecraft-bedrock"

// GameDownload is one explicit Bedrock dedicated-server distribution link.
// A version can be offered in more than one channel and platform.
type GameDownload struct {
	Channel  string `json:"channel"`
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

type GameVersion struct {
	ID                         string         `json:"id"`
	HistoricalSourceSnapshotID string         `json:"historicalSourceSnapshotId,omitempty"`
	Type                       string         `json:"type,omitempty"`
	Stable                     *bool          `json:"stable,omitempty"`
	ComplianceLevel            *uint32        `json:"complianceLevel,omitempty"`
	URL                        string         `json:"url,omitempty"`
	SHA1                       string         `json:"sha1,omitempty"`
	Time                       string         `json:"time,omitempty"`
	ReleaseTime                string         `json:"releaseTime,omitempty"`
	Downloads                  []GameDownload `json:"downloads,omitempty"`
}

// Latest holds the explicit release and snapshot pointers from Mojang's manifest.
type Latest struct {
	Release  string `json:"release"`
	Snapshot string `json:"snapshot"`
}
type LoaderVersion struct {
	ID                         string `json:"id"`
	HistoricalSourceSnapshotID string `json:"historicalSourceSnapshotId,omitempty"`
	Maven                      string `json:"maven,omitempty"`
	URL                        string `json:"url,omitempty"`
	Stable                     *bool  `json:"stable,omitempty"`
	ReleasedAt                 string `json:"releasedAt,omitempty"`
}
type Pair struct {
	GameVersion   string `json:"gameVersion"`
	LoaderVersion string `json:"loaderVersion"`
	EvidenceURL   string `json:"evidenceUrl"`
	Target        string `json:"target,omitempty"`
}
type Compatibility struct {
	Status string `json:"status"`
	Pairs  []Pair `json:"pairs"`
}
type Catalog struct {
	SchemaVersion  int             `json:"schemaVersion"`
	GameID         string          `json:"gameId"`
	Provider       string          `json:"provider"`
	Coverage       string          `json:"coverage,omitempty"`
	Latest         *Latest         `json:"latest,omitempty"`
	GameVersions   []GameVersion   `json:"gameVersions"`
	LoaderVersions []LoaderVersion `json:"loaderVersions"`
	Compatibility  Compatibility   `json:"compatibility"`
}
type Source struct {
	URL          string    `json:"url"`
	ContentType  string    `json:"contentType"`
	SHA256       string    `json:"sha256"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	FetchedAt    time.Time `json:"fetchedAt"`
	Body         []byte    `json:"-"`
}
type Bundle struct {
	Catalog Catalog
	Sources []Source
}
