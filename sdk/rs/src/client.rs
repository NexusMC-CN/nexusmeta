use std::time::Duration;

use reqwest::{redirect, StatusCode, Url};
use sha2::{Digest, Sha256};

use crate::catalog::is_catalog_provider;
use crate::manifest::{digest_id, Index};
use crate::{Catalog, Error, FileEntry, InstallationPlan, Manifest, Report};

const INDEX_LIMIT: usize = 64 << 10;
const MANIFEST_LIMIT: usize = 4 << 20;
const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);

/// A read-only client for a caller-selected NexusMeta HTTP(S) origin.
#[derive(Clone)]
pub struct Client {
    origin: Url,
    http: reqwest::Client,
}

/// A verified manifest with reads pinned to its immutable snapshot ID.
pub struct Snapshot {
    client: Client,
    id: String,
    manifest: Manifest,
}

impl Client {
    /// Accepts an HTTP(S) origin with an optional trailing slash.
    pub fn new(base_url: &str) -> Result<Self, Error> {
        let origin = parse_origin(base_url)?;
        let http = reqwest::Client::builder()
            .timeout(REQUEST_TIMEOUT)
            .redirect(redirect::Policy::none())
            .build()?;
        Ok(Self { origin, http })
    }

    /// Loads the current entry point and verifies the manifest against its ID.
    pub async fn open_snapshot(&self) -> Result<Snapshot, Error> {
        let bytes = self.get("/v1/index.json", INDEX_LIMIT).await?;
        let index: Index = serde_json::from_slice(&bytes)?;
        index.validate()?;

        let bytes = self.get(&index.manifest_url, MANIFEST_LIMIT).await?;
        verify_digest(&bytes, &index.snapshot_id)?;
        let manifest: Manifest = serde_json::from_slice(&bytes)?;
        manifest.validate()?;
        Ok(Snapshot {
            client: self.clone(),
            id: index.snapshot_id,
            manifest,
        })
    }

    async fn get(&self, path: &str, limit: usize) -> Result<Vec<u8>, Error> {
        let url = self
            .origin
            .join(path)
            .map_err(|_| Error::InvalidDocument("URL path"))?;
        let mut response = self.http.get(url).send().await?;
        if response.status() != StatusCode::OK {
            return Err(Error::HttpStatus(response.status().as_u16()));
        }
        if response
            .content_length()
            .is_some_and(|length| length > limit as u64)
        {
            return Err(Error::LimitExceeded);
        }
        // The limit and digest apply to decoded file bytes, including gzip responses.
        let mut body = Vec::new();
        while let Some(chunk) = response.chunk().await? {
            if chunk.len() > limit - body.len() {
                return Err(Error::LimitExceeded);
            }
            body.extend_from_slice(&chunk);
        }
        Ok(body)
    }
}

impl Snapshot {
    pub fn id(&self) -> &str {
        &self.id
    }

    pub fn manifest(&self) -> &Manifest {
        &self.manifest
    }

    pub fn files(&self) -> &[FileEntry] {
        &self.manifest.files
    }

    /// Reads a listed path and verifies its exact size and SHA-256 digest.
    pub async fn read(&self, path: &str) -> Result<Vec<u8>, Error> {
        let entry = self
            .files()
            .iter()
            .find(|entry| entry.path == path)
            .ok_or(Error::NotListed)?;
        let url_path = format!("/v1/snapshots/{}/{}", self.id, entry.path);
        let bytes = self.client.get(&url_path, entry.size).await?;
        if bytes.len() != entry.size {
            return Err(Error::Integrity);
        }
        verify_digest(&bytes, &entry.sha256)?;
        Ok(bytes)
    }

    pub async fn catalog(&self, provider: &str) -> Result<Catalog, Error> {
        if !is_catalog_provider(provider) {
            return Err(Error::InvalidDocument("catalog provider"));
        }
        let bytes = self.read(&format!("catalogs/{provider}.json")).await?;
        let catalog: Catalog = serde_json::from_slice(&bytes)?;
        catalog
            .validate_for_provider(provider)
            .map_err(Error::InvalidDocument)?;
        Ok(catalog)
    }

    /// Reads a published report by the digest of its original JSON bytes.
    pub async fn resource_report(&self, report_id: &str) -> Result<Report, Error> {
        let bytes = self.read_document("resources", report_id).await?;
        let report: Report = serde_json::from_slice(&bytes)?;
        if report.schema_version != 1 || report.document_type != "resource_report" {
            return Err(Error::InvalidDocument("resource report"));
        }
        Ok(report)
    }

    pub async fn installation_plan(&self, plan_id: &str) -> Result<InstallationPlan, Error> {
        let bytes = self.read_document("installations", plan_id).await?;
        let plan: InstallationPlan = serde_json::from_slice(&bytes)?;
        if plan.schema_version != 1 || plan.document_type != "installation_plan" {
            return Err(Error::InvalidDocument("installation plan"));
        }
        Ok(plan)
    }

    async fn read_document(&self, kind: &str, id: &str) -> Result<Vec<u8>, Error> {
        if !digest_id(id) {
            return Err(Error::InvalidDocument("document ID"));
        }
        self.read(&format!("{kind}/{id}.json")).await
    }
}

fn parse_origin(base_url: &str) -> Result<Url, Error> {
    let (scheme, authority) = base_url.split_once("://").ok_or(Error::InvalidBaseUrl)?;
    let authority = authority.strip_suffix('/').unwrap_or(authority);
    if !(scheme.eq_ignore_ascii_case("http") || scheme.eq_ignore_ascii_case("https"))
        || authority.is_empty()
        || authority.contains(['/', '\\', '?', '#', '@'])
        || authority
            .chars()
            .any(|character| character.is_whitespace() || character.is_control())
    {
        return Err(Error::InvalidBaseUrl);
    }
    let url = Url::parse(base_url).map_err(|_| Error::InvalidBaseUrl)?;
    if url.host().is_none() {
        return Err(Error::InvalidBaseUrl);
    }
    Ok(url)
}

fn verify_digest(bytes: &[u8], expected: &str) -> Result<(), Error> {
    if format!("{:x}", Sha256::digest(bytes)) != expected {
        return Err(Error::Integrity);
    }
    Ok(())
}
