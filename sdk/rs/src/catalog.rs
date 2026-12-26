use std::collections::{HashMap, HashSet};

use nexusmeta_protocol::deserialize_null_default;
use serde::{Deserialize, Serialize};
use time::{format_description::well_known::Rfc3339, OffsetDateTime};
use url::Url;

const JAVA: &str = "minecraft-java";
const BEDROCK: &str = "minecraft-bedrock";
const MAX_VERSIONS: usize = 100_000;
const MAX_PAIRS: usize = 200_000;

/// A provider's version inventory and explicit compatibility evidence.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Catalog {
    pub schema_version: u32,
    pub game_id: String,
    pub provider: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub coverage: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub latest: Option<Latest>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub game_versions: Vec<GameVersion>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub loader_versions: Vec<LoaderVersion>,
    pub compatibility: Compatibility,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct GameVersion {
    pub id: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub historical_source_snapshot_id: Option<String>,
    #[serde(rename = "type", skip_serializing_if = "Option::is_none")]
    pub version_type: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stable: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub compliance_level: Option<u32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha1: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub time: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub release_time: Option<String>,
    #[serde(
        default,
        deserialize_with = "deserialize_null_default",
        skip_serializing_if = "Vec::is_empty"
    )]
    pub downloads: Vec<GameDownload>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct GameDownload {
    pub channel: String,
    pub platform: String,
    pub url: String,
}

/// Mojang's pointers for the current Java release and snapshot.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Latest {
    pub release: String,
    pub snapshot: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LoaderVersion {
    pub id: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub historical_source_snapshot_id: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub maven: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stable: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub released_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Pair {
    pub game_version: String,
    pub loader_version: String,
    pub evidence_url: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub target: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Compatibility {
    pub status: CompatibilityStatus,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub pairs: Vec<Pair>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum CompatibilityStatus {
    Known,
    Partial,
    Unknown,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum PairSupport {
    Supported,
    Unsupported,
    Unknown,
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum ProviderKind {
    Java,
    BedrockServer,
    BedrockLoader,
}

fn provider_kind(provider: &str) -> Option<ProviderKind> {
    match provider {
        "minecraft" | "fabric" | "quilt" | "forge" | "neoforge" => Some(ProviderKind::Java),
        "bedrock-server" => Some(ProviderKind::BedrockServer),
        "endstone" | "levilamina" => Some(ProviderKind::BedrockLoader),
        _ => None,
    }
}

pub(crate) fn is_catalog_provider(provider: &str) -> bool {
    provider_kind(provider).is_some()
}

impl Catalog {
    /// Uses explicit Java pairs. A missing pair in a complete catalog is unsupported.
    pub fn check_pair(&self, game_version: &str, loader_version: &str) -> PairSupport {
        self.check_pair_for_target(game_version, loader_version, "")
    }

    /// Uses explicit pairs for the requested Bedrock target. An empty target selects Java.
    pub fn check_pair_for_target(
        &self,
        game_version: &str,
        loader_version: &str,
        target: &str,
    ) -> PairSupport {
        if !matches!(
            (self.game_id.as_str(), target),
            (JAVA, "") | (BEDROCK, "server" | "client")
        ) {
            return PairSupport::Unknown;
        }
        if self.compatibility.pairs.iter().any(|pair| {
            pair.game_version == game_version
                && pair.loader_version == loader_version
                && pair.target.as_deref().unwrap_or_default() == target
        }) {
            return PairSupport::Supported;
        }
        match self.compatibility.status {
            CompatibilityStatus::Known => PairSupport::Unsupported,
            _ => PairSupport::Unknown,
        }
    }

    pub(crate) fn validate_for_provider(&self, provider: &str) -> Result<(), &'static str> {
        let kind = provider_kind(provider).ok_or("unknown catalog provider")?;
        if self.schema_version != 1 || self.provider != provider {
            return Err("invalid catalog identity");
        }

        let coverage = self.coverage.as_deref().unwrap_or_default();
        let edition_bounds = match kind {
            ProviderKind::Java => self.game_id == JAVA && coverage.is_empty(),
            ProviderKind::BedrockServer => {
                self.game_id == BEDROCK
                    && matches!(coverage, "current_only" | "observed_history")
                    && !self.game_versions.is_empty()
                    && self.loader_versions.is_empty()
                    && self.compatibility.status == CompatibilityStatus::Unknown
            }
            ProviderKind::BedrockLoader => {
                self.game_id == BEDROCK
                    && coverage == "published_releases"
                    && !self.loader_versions.is_empty()
                    && self.compatibility.status == CompatibilityStatus::Partial
            }
        };
        if !edition_bounds {
            return Err("invalid catalog edition or coverage");
        }
        if self.game_versions.len() > MAX_VERSIONS
            || self.loader_versions.len() > MAX_VERSIONS
            || self.compatibility.pairs.len() > MAX_PAIRS
            || (self.game_versions.is_empty() && self.loader_versions.is_empty())
        {
            return Err("invalid catalog collection limits");
        }

        let mut games = HashMap::with_capacity(self.game_versions.len());
        for version in &self.game_versions {
            if !valid_game_version(version, kind)
                || games.insert(version.id.as_str(), version).is_some()
            {
                return Err("invalid catalog game version");
            }
        }
        if kind == ProviderKind::BedrockServer {
            let has_history = self.game_versions.iter().any(|version| {
                version
                    .historical_source_snapshot_id
                    .as_deref()
                    .is_some_and(|id| !id.is_empty())
            });
            if has_history != (coverage == "observed_history") {
                return Err("invalid catalog history coverage");
            }
        }
        if let Some(latest) = &self.latest {
            let has_current_type = |id: &str, version_type: &str| {
                games.get(id).is_some_and(|version| {
                    version.version_type.as_deref() == Some(version_type)
                        && version
                            .historical_source_snapshot_id
                            .as_deref()
                            .unwrap_or_default()
                            .is_empty()
                })
            };
            if provider != "minecraft"
                || !has_current_type(&latest.release, "release")
                || !has_current_type(&latest.snapshot, "snapshot")
            {
                return Err("invalid catalog latest pointers");
            }
        }

        let mut loaders = HashSet::with_capacity(self.loader_versions.len());
        for version in &self.loader_versions {
            if !valid_loader_version(version, kind) || !loaders.insert(version.id.as_str()) {
                return Err("invalid catalog loader version");
            }
        }
        if self.compatibility.status == CompatibilityStatus::Unknown
            && !self.compatibility.pairs.is_empty()
        {
            return Err("unknown catalog compatibility has explicit evidence");
        }
        let mut pairs = HashSet::with_capacity(self.compatibility.pairs.len());
        for pair in &self.compatibility.pairs {
            let target = pair.target.as_deref().unwrap_or_default();
            let valid_target = match kind {
                ProviderKind::Java => target.is_empty(),
                ProviderKind::BedrockLoader if provider == "endstone" => target == "server",
                _ => matches!(target, "server" | "client"),
            };
            if !games.contains_key(pair.game_version.as_str())
                || !loaders.contains(pair.loader_version.as_str())
                || !valid_https_url(&pair.evidence_url)
                || !valid_target
                || !pairs.insert((&pair.game_version, &pair.loader_version, target))
            {
                return Err("invalid catalog compatibility pair");
            }
        }
        Ok(())
    }
}

fn valid_game_version(version: &GameVersion, kind: ProviderKind) -> bool {
    let version_type = version.version_type.as_deref().unwrap_or_default();
    valid_version_id(&version.id)
        && optional(version.url.as_deref(), valid_https_url)
        && optional(version.historical_source_snapshot_id.as_deref(), |value| {
            valid_digest(value, 64)
        })
        && optional(version.sha1.as_deref(), |value| valid_digest(value, 40))
        && optional(version.time.as_deref(), valid_timestamp)
        && optional(version.release_time.as_deref(), valid_timestamp)
        && match kind {
            ProviderKind::Java => {
                matches!(
                    version_type,
                    "" | "release" | "snapshot" | "old_alpha" | "old_beta"
                ) && version.downloads.is_empty()
            }
            ProviderKind::BedrockServer => {
                version_type.is_empty() && valid_bedrock_downloads(version)
            }
            ProviderKind::BedrockLoader => version_type.is_empty() && version.downloads.is_empty(),
        }
}

fn valid_loader_version(version: &LoaderVersion, kind: ProviderKind) -> bool {
    valid_version_id(&version.id)
        && optional(version.url.as_deref(), valid_https_url)
        && optional(version.historical_source_snapshot_id.as_deref(), |value| {
            valid_digest(value, 64)
        })
        && optional(version.maven.as_deref(), |value| {
            value.len() <= 1024 && !value.chars().any(char::is_control)
        })
        && optional(version.released_at.as_deref(), |value| {
            kind != ProviderKind::Java && valid_timestamp(value)
        })
}

fn valid_version_id(value: &str) -> bool {
    !value.is_empty()
        && value.len() <= 256
        && value.trim() == value
        && !matches!(value, "." | "..")
        && !value.contains(['/', '\\'])
        && !value.chars().any(char::is_control)
}

fn optional(value: Option<&str>, validate: impl FnOnce(&str) -> bool) -> bool {
    let value = value.unwrap_or_default();
    value.is_empty() || validate(value)
}

fn valid_digest(value: &str, size: usize) -> bool {
    value.len() == size
        && value
            .bytes()
            .all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte))
}

fn valid_https_url(value: &str) -> bool {
    if value.len() > 4096
        || value.contains(['\r', '\n', '\0'])
        || !value
            .get(..8)
            .is_some_and(|prefix| prefix.eq_ignore_ascii_case("https://"))
    {
        return false;
    }
    Url::parse(value).is_ok_and(|url| {
        url.has_host()
            && url.username().is_empty()
            && url.password().is_none()
            && url.fragment().unwrap_or_default().is_empty()
    })
}

fn valid_bedrock_downloads(version: &GameVersion) -> bool {
    let mut version_segments = version.id.split('.');
    if !(3..=4).contains(&version_segments.clone().count())
        || !version_segments
            .all(|part| !part.is_empty() && part.bytes().all(|byte| byte.is_ascii_digit()))
        || !(1..=4).contains(&version.downloads.len())
    {
        return false;
    }
    let mut seen = HashSet::new();
    version.downloads.iter().all(|download| {
        let directory = match (download.channel.as_str(), download.platform.as_str()) {
            ("release", "windows") => "bin-win",
            ("release", "linux") => "bin-linux",
            ("preview", "windows") => "bin-win-preview",
            ("preview", "linux") => "bin-linux-preview",
            _ => return false,
        };
        seen.insert(directory)
            && download.url == format!("https://www.minecraft.net/bedrockdedicatedserver/{directory}/bedrock-server-{}.zip", version.id)
    })
}

fn valid_timestamp(value: &str) -> bool {
    // The Go and TypeScript readers also accept a decimal comma.
    if value.contains(',') {
        OffsetDateTime::parse(&value.replacen(',', ".", 1), &Rfc3339).is_ok()
    } else {
        OffsetDateTime::parse(value, &Rfc3339).is_ok()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::{json, Value};

    const PUBLISHER_CATALOG: &str = include_str!("../../npm/tests/fixtures/publisher/file-0.json");

    fn fabric_catalog() -> Value {
        json!({
            "schemaVersion": 1,
            "provider": "fabric",
            "gameId": "minecraft-java",
            "gameVersions": [{"id": "1.21"}],
            "loaderVersions": [{"id": "0.16.9"}],
            "compatibility": {
                "status": "known",
                "pairs": [{
                    "gameVersion": "1.21",
                    "loaderVersion": "0.16.9",
                    "evidenceUrl": "https://meta.fabricmc.net/example"
                }]
            }
        })
    }

    #[test]
    fn publisher_catalog_normalizes_null_slices() {
        let catalog: Catalog = serde_json::from_str(PUBLISHER_CATALOG).unwrap();
        assert!(catalog.validate_for_provider("minecraft").is_ok());
        assert_eq!(catalog.game_versions[0].id, "1.21");
        assert!(catalog.loader_versions.is_empty());
        assert!(catalog.compatibility.pairs.is_empty());
        assert_eq!(catalog.check_pair("1.21", "unlisted"), PairSupport::Unknown);
    }

    #[test]
    fn pair_support_uses_explicit_evidence_and_catalog_coverage() {
        let catalog: Catalog = serde_json::from_value(fabric_catalog()).unwrap();
        assert!(catalog.validate_for_provider("fabric").is_ok());
        assert_eq!(catalog.check_pair("1.21", "0.16.9"), PairSupport::Supported);
        assert_eq!(
            catalog.check_pair("1.21", "missing"),
            PairSupport::Unsupported
        );
        assert_eq!(
            catalog.check_pair_for_target("1.21", "0.16.9", "server"),
            PairSupport::Unknown
        );

        let mut bedrock = fabric_catalog();
        bedrock["provider"] = json!("endstone");
        bedrock["gameId"] = json!("minecraft-bedrock");
        bedrock["coverage"] = json!("published_releases");
        bedrock["compatibility"]["status"] = json!("partial");
        bedrock["compatibility"]["pairs"][0]["target"] = json!("server");
        let catalog: Catalog = serde_json::from_value(bedrock.clone()).unwrap();
        assert!(catalog.validate_for_provider("endstone").is_ok());
        assert_eq!(catalog.check_pair("1.21", "0.16.9"), PairSupport::Unknown);
        assert_eq!(
            catalog.check_pair_for_target("1.21", "0.16.9", "server"),
            PairSupport::Supported
        );
        assert_eq!(
            catalog.check_pair_for_target("1.21", "0.16.9", "client"),
            PairSupport::Unknown
        );

        bedrock["compatibility"]["pairs"][0]["target"] = json!("client");
        let invalid: Catalog = serde_json::from_value(bedrock).unwrap();
        assert!(invalid.validate_for_provider("endstone").is_err());
    }

    #[test]
    fn rejects_identity_and_inconsistent_evidence() {
        let catalog = fabric_catalog();
        let wrong_provider: Catalog = serde_json::from_value(catalog.clone()).unwrap();
        assert!(wrong_provider.validate_for_provider("quilt").is_err());
        for (field, value) in [
            ("gameVersion", "unknown"),
            ("evidenceUrl", "http://example.com"),
            ("target", "server"),
        ] {
            let mut invalid = catalog.clone();
            invalid["compatibility"]["pairs"][0][field] = json!(value);
            let invalid: Catalog = serde_json::from_value(invalid).unwrap();
            assert!(
                invalid.validate_for_provider("fabric").is_err(),
                "accepted {field}"
            );
        }
    }
}
