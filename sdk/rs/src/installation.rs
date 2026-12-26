use std::collections::BTreeMap;

use nexusmeta_protocol::deserialize_null_default;
use serde::{Deserialize, Serialize};
use serde_json::Value;

/// Declarative installation metadata. The SDK does not execute launch commands or processors.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct InstallationPlan {
    pub schema_version: u32,
    pub document_type: String,
    pub game_id: String,
    pub game_version: String,
    pub loader: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub loader_version: Option<String>,
    pub side: String,
    pub target: Target,
    pub status: String,
    pub java: JavaRequirement,
    pub launch: Launch,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub downloads: Vec<Download>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub libraries: Vec<Library>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub asset_index: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub logging: Option<Value>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub profiles: Vec<Profile>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub installer: Option<Installer>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub sources: Vec<InstallationSource>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub diagnostics: Vec<InstallationDiagnostic>,
    #[serde(flatten)]
    pub extra: BTreeMap<String, Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Target {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub os: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub arch: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct JavaRequirement {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub major_version: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub component: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Launch {
    pub mode: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub main_class: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub inherits_from: Option<String>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub game_arguments: Vec<Value>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub jvm_arguments: Vec<Value>,
    #[serde(default, deserialize_with = "deserialize_null_default")]
    pub default_user_jvm_arguments: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub legacy_arguments: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub jar: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Download {
    pub id: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub path: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha1: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha256: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha512: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub size: Option<i64>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Library {
    pub name: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub repository_url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub artifact: Option<Download>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub classifiers: Option<BTreeMap<String, Download>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub rules: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub natives: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub extract: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub include_in_classpath: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub downloadable: Option<bool>,
    pub raw: Value,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Profile {
    pub kind: String,
    pub data: Value,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub source_index: Option<i64>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct InstallationSource {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub kind: Option<String>,
    pub url: String,
    pub sha256: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha1: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha1_verified: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub fetched_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Installer {
    pub format: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub spec: Option<i64>,
    pub minecraft: String,
    pub version: String,
    pub input_sha256: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub source_index: Option<i64>,
    pub input_size: i64,
    pub execution_required: bool,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub processors: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub data: Option<Value>,
    #[serde(deserialize_with = "deserialize_null_default")]
    pub libraries: Vec<Library>,
    pub raw_profile: Value,
    #[serde(
        default,
        deserialize_with = "deserialize_null_default",
        skip_serializing_if = "Vec::is_empty"
    )]
    pub embedded_files: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct InstallationDiagnostic {
    pub code: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub field: Option<String>,
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    const PUBLISHER_PLAN: &str = include_str!("../../npm/tests/fixtures/publisher/file-3.json");

    #[test]
    fn decodes_go_publisher_plan_with_null_argument_lists() {
        let plan: InstallationPlan = serde_json::from_str(PUBLISHER_PLAN).unwrap();
        assert_eq!(plan.schema_version, 1);
        assert_eq!(plan.document_type, "installation_plan");
        assert_eq!(plan.game_version, "1.21");
        assert_eq!(plan.launch.mode, "client");
        assert!(plan.launch.game_arguments.is_empty());
        assert!(plan.launch.jvm_arguments.is_empty());
        assert!(plan.launch.default_user_jvm_arguments.is_empty());
    }

    #[test]
    fn preserves_conditional_launch_arguments_and_plan_extensions() {
        let mut wire: Value = serde_json::from_str(PUBLISHER_PLAN).unwrap();
        let argument = json!({"rules": [{"action": "allow", "os": {"name": "linux"}}], "value": "-Dexample=true"});
        wire["launch"]["jvm_arguments"] = json!([argument.clone()]);
        wire["custom"] = json!({"data": [1, 2, 3]});
        let plan: InstallationPlan = serde_json::from_value(wire).unwrap();
        assert_eq!(plan.launch.jvm_arguments, vec![argument]);
        assert_eq!(plan.extra["custom"], json!({"data": [1, 2, 3]}));
        assert_eq!(
            serde_json::to_value(plan).unwrap()["custom"],
            json!({"data": [1, 2, 3]})
        );
    }

    #[test]
    fn preserves_current_publisher_launch_and_provenance_fields() {
        let mut wire: Value = serde_json::from_str(PUBLISHER_PLAN).unwrap();
        let argument = json!({"rules": [{"action": "allow"}], "value": "-Xmx2G"});
        wire["launch"]["default_user_jvm_arguments"] = json!([argument]);
        wire["libraries"] = json!([{
            "name": "example:library:1.0",
            "include_in_classpath": false,
            "downloadable": true,
            "raw": {}
        }]);
        wire["profiles"] = json!([{"kind": "version", "data": {}, "source_index": 0}]);
        wire["sources"] = json!([{
            "kind": "version_manifest",
            "url": "https://example.com/manifest.json",
            "sha256": "a".repeat(64),
            "fetched_at": "2026-12-26T09:00:00Z"
        }]);
        wire["installer"] = json!({
            "format": "forge",
            "minecraft": "1.21",
            "version": "1.0",
            "input_sha256": "b".repeat(64),
            "source_index": 0,
            "input_size": 1,
            "execution_required": false,
            "processors": [],
            "libraries": [],
            "raw_profile": {}
        });
        let plan: InstallationPlan = serde_json::from_value(wire.clone()).unwrap();
        let encoded = serde_json::to_value(plan).unwrap();
        for key in ["libraries", "profiles", "sources", "installer"] {
            assert_eq!(encoded[key], wire[key], "changed publisher field {key}");
        }
        assert_eq!(
            encoded["launch"]["default_user_jvm_arguments"],
            wire["launch"]["default_user_jvm_arguments"]
        );

        wire["launch"]["default_user_jvm_arguments"] = Value::Null;
        let plan: InstallationPlan = serde_json::from_value(wire).unwrap();
        assert_eq!(
            serde_json::to_value(plan).unwrap()["launch"]["default_user_jvm_arguments"],
            json!([])
        );
    }
}
