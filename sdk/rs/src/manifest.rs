use std::collections::HashSet;

use serde::{Deserialize, Deserializer};
use time::{format_description::well_known::Rfc3339, OffsetDateTime};

use crate::{catalog::is_catalog_provider, Error};

const SNAPSHOT_LIMIT: usize = 64 << 20;
const SOURCE_LIMIT: usize = 16 << 20;
const DOCUMENT_LIMIT: usize = 4 << 20;
const FILES_LIMIT: usize = 1024;
const PROVIDERS_LIMIT: usize = 8;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct Index {
    schema_version: u32,
    pub(crate) snapshot_id: String,
    pub(crate) manifest_url: String,
    published_at: String,
}

impl Index {
    pub(crate) fn validate(&self) -> Result<(), Error> {
        if self.schema_version != 1
            || !digest_id(&self.snapshot_id)
            || self.manifest_url != format!("/v1/snapshots/{}/manifest.json", self.snapshot_id)
            || timestamp(&self.published_at).is_none()
        {
            return Err(Error::InvalidDocument("snapshot index"));
        }
        Ok(())
    }
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Manifest {
    pub schema_version: u32,
    pub created_at: String,
    pub files: Vec<FileEntry>,
    #[serde(default)]
    pub providers: Vec<ProviderStatus>,
    #[serde(default, deserialize_with = "deserialize_present")]
    pub catalog_refresh: Option<CatalogRefresh>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct FileEntry {
    pub path: String,
    pub sha256: String,
    pub size: usize,
    pub content_type: String,
    pub provider: String,
    pub source: Option<Source>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Source {
    pub url: String,
    pub content_type: String,
    pub sha256: String,
    pub fetched_at: String,
    pub etag: Option<String>,
    pub last_modified: Option<String>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ProviderStatus {
    pub provider: String,
    pub state: ProviderState,
    #[serde(default, deserialize_with = "deserialize_present")]
    pub origin_snapshot_id: Option<String>,
    #[serde(default, deserialize_with = "deserialize_present")]
    pub source_fetched_at: Option<String>,
    #[serde(default)]
    pub historical: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ProviderState {
    Refreshed,
    Retained,
    Untouched,
    Missing,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct CatalogRefresh {
    pub mode: RefreshMode,
    pub started_at: String,
    pub completed_at: String,
    pub selected_providers: Vec<String>,
    #[serde(default)]
    pub failed_providers: Vec<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum RefreshMode {
    Publish,
    Sync,
    SyncPartial,
}

impl Manifest {
    pub(crate) fn validate(&self) -> Result<(), Error> {
        if self.schema_version != 1 || self.files.is_empty() {
            return Err(Error::InvalidDocument("snapshot manifest"));
        }
        if self.files.len() > FILES_LIMIT {
            return Err(Error::LimitExceeded);
        }
        let created_at =
            timestamp(&self.created_at).ok_or(Error::InvalidDocument("manifest timestamp"))?;
        validate_providers(&self.providers)?;
        if let Some(refresh) = &self.catalog_refresh {
            refresh.validate(created_at)?;
        }

        let mut seen = HashSet::with_capacity(self.files.len());
        let mut total = 0;
        for file in &self.files {
            if !digest_id(&file.sha256) || !seen.insert(file.path.as_str()) {
                return Err(Error::InvalidDocument("manifest file"));
            }
            let file_limit = file.validate_path()?;
            if file.size > file_limit || file.size > SNAPSHOT_LIMIT - total {
                return Err(Error::LimitExceeded);
            }
            total += file.size;
        }
        Ok(())
    }
}

impl FileEntry {
    fn validate_path(&self) -> Result<usize, Error> {
        let invalid = Error::InvalidDocument("manifest file path");
        let (category, relative) = self.path.split_once('/').ok_or(invalid)?;
        if self.path.len() > 4096 || !relative.split('/').all(valid_segment) {
            return Err(Error::InvalidDocument("manifest file path"));
        }
        match category {
            "catalogs" => Ok(SNAPSHOT_LIMIT),
            "sources" => Ok(SOURCE_LIMIT),
            "resources" | "installations"
                if relative == format!("{}.json", self.sha256)
                    && self.content_type == "application/json"
                    && self.source.is_none() =>
            {
                Ok(DOCUMENT_LIMIT)
            }
            _ => Err(Error::InvalidDocument("manifest file path")),
        }
    }
}

fn validate_providers(providers: &[ProviderStatus]) -> Result<(), Error> {
    if providers.len() > PROVIDERS_LIMIT {
        return Err(Error::InvalidDocument("manifest provider states"));
    }
    let mut seen = HashSet::new();
    for provider in providers {
        let has_time = provider
            .source_fetched_at
            .as_deref()
            .and_then(timestamp)
            .is_some();
        let state_valid = match provider.state {
            ProviderState::Missing => {
                provider.source_fetched_at.is_none()
                    && provider.origin_snapshot_id.is_none()
                    && !provider.historical
            }
            ProviderState::Refreshed => has_time,
            ProviderState::Retained | ProviderState::Untouched => {
                has_time && provider.origin_snapshot_id.is_some()
            }
        };
        if !state_valid
            || !is_catalog_provider(&provider.provider)
            || !seen.insert(&provider.provider)
            || provider
                .origin_snapshot_id
                .as_deref()
                .is_some_and(|id| !digest_id(id))
        {
            return Err(Error::InvalidDocument("manifest provider states"));
        }
    }
    Ok(())
}

impl CatalogRefresh {
    fn validate(&self, created_at: OffsetDateTime) -> Result<(), Error> {
        let start = timestamp(&self.started_at);
        let end = timestamp(&self.completed_at);
        let valid_time =
            matches!((start, end), (Some(start), Some(end)) if start <= end && end <= created_at);
        let selected = &self.selected_providers;
        let failed = &self.failed_providers;
        if !valid_time
            || selected.is_empty()
            || selected.len() > PROVIDERS_LIMIT
            || !selected
                .iter()
                .all(|provider| is_catalog_provider(provider))
            || !strictly_sorted(selected)
            || !strictly_sorted(failed)
            || (!failed.is_empty() && self.mode != RefreshMode::SyncPartial)
            || !failed
                .iter()
                .all(|provider| selected.binary_search(provider).is_ok())
        {
            return Err(Error::InvalidDocument("catalog refresh"));
        }
        Ok(())
    }
}

fn strictly_sorted(items: &[String]) -> bool {
    items.windows(2).all(|pair| pair[0] < pair[1])
}

fn valid_segment(segment: &str) -> bool {
    !segment.is_empty()
        && segment != "."
        && segment != ".."
        && segment
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || b"._-".contains(&byte))
}

pub(crate) fn digest_id(value: &str) -> bool {
    value.len() == 64
        && value
            .bytes()
            .all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte))
}

fn deserialize_present<'de, T, D>(deserializer: D) -> Result<Option<T>, D::Error>
where
    T: Deserialize<'de>,
    D: Deserializer<'de>,
{
    T::deserialize(deserializer).map(Some)
}

fn timestamp(value: &str) -> Option<OffsetDateTime> {
    OffsetDateTime::parse(value, &Rfc3339).ok()
}
