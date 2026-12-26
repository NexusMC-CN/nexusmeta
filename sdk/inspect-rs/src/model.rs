use std::collections::HashMap;

use serde::{Deserialize, Serialize};
use serde_json::Value;

/// The version 1 resource report produced by nexusmeta-inspect-go.
/// Report statuses (including invalid/unrecognized) are data, not call errors.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Report {
	pub schema_version: u32,
	pub document_type: String,
	pub input_sha256: String,
	pub input_size: i64,
	pub status: String,
	pub components: Vec<Component>,
	pub descriptors: Vec<Descriptor>,
	pub diagnostics: Vec<Diagnostic>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Component {
	pub game_id: String,
	pub kind: String,
	pub loader: String,
	#[serde(default, skip_serializing_if = "Option::is_none")]
	pub id: Option<String>,
	#[serde(default, skip_serializing_if = "Option::is_none")]
	pub version: Option<String>,
	#[serde(default, skip_serializing_if = "Option::is_none")]
	pub display_name: Option<String>,
	#[serde(default, skip_serializing_if = "Option::is_none")]
	pub environment: Option<String>,
	pub scope: String,
	pub descriptor_path: String,
	pub descriptor_sha256: String,
	pub constraints: HashMap<String, Value>,
	pub dependencies: Value,
	#[serde(default, skip_serializing_if = "Vec::is_empty")]
	pub structure: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Descriptor {
	pub path: String,
	pub sha256: String,
	pub format: String,
	#[serde(default, skip_serializing_if = "Option::is_none")]
	pub raw: Option<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Diagnostic {
	pub code: String,
	pub severity: String,
	#[serde(default, skip_serializing_if = "Option::is_none")]
	pub descriptor_path: Option<String>,
	pub message: String,
}
