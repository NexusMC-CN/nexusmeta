// Package nexusmeta reads and verifies immutable NexusMeta v1 snapshots.
// It does not download or execute game artifacts or installer processors.
package nexusmeta

import "time"

type Index struct {
	SchemaVersion int       `json:"schemaVersion"`
	SnapshotID    string    `json:"snapshotId"`
	ManifestURL   string    `json:"manifestUrl"`
	PublishedAt   time.Time `json:"publishedAt"`
}
type Source struct {
	URL          string    `json:"url"`
	ContentType  string    `json:"contentType"`
	SHA256       string    `json:"sha256"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	FetchedAt    time.Time `json:"fetchedAt"`
}
type File struct {
	Path        string  `json:"path"`
	SHA256      string  `json:"sha256"`
	Size        int64   `json:"size"`
	ContentType string  `json:"contentType"`
	Provider    string  `json:"provider"`
	Source      *Source `json:"source,omitempty"`
}
type Manifest struct {
	SchemaVersion  int              `json:"schemaVersion"`
	CreatedAt      time.Time        `json:"createdAt"`
	Files          []File           `json:"files"`
	Providers      []ProviderStatus `json:"providers,omitempty"`
	CatalogRefresh *RefreshRun      `json:"catalogRefresh,omitempty"`
}
type RefreshRun struct {
	Mode              string    `json:"mode"`
	StartedAt         time.Time `json:"startedAt"`
	CompletedAt       time.Time `json:"completedAt"`
	SelectedProviders []string  `json:"selectedProviders"`
	FailedProviders   []string  `json:"failedProviders,omitempty"`
}
type ProviderStatus struct {
	Provider         string    `json:"provider"`
	State            string    `json:"state"`
	OriginSnapshotID string    `json:"originSnapshotId,omitempty"`
	SourceFetchedAt  time.Time `json:"sourceFetchedAt,omitempty"`
	Historical       bool      `json:"historical,omitempty"`
}
