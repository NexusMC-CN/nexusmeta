//! Native Rust bindings to the existing, bounded NexusMeta Go parser.
//! Calls are synchronous; applications should use a blocking worker for large files.

mod bridge;
mod error;
mod model;
mod runtime;

use std::{path::Path, time::Duration};

use bridge::{InspectBridge, InspectBridgeImpl};
use serde::Deserialize;

pub use error::InspectError;
pub use model::{Component, Descriptor, Diagnostic, Report};

const MAX_INPUT_BYTES: usize = 256 << 20;
const MAX_NAME_BYTES: usize = 1024;
const MAX_PATH_BYTES: usize = 32768;

/// A bounded per-call deadline, rounded up to milliseconds (maximum u32::MAX ms).
#[derive(Debug, Clone, Copy)]
pub struct Inspector {
	timeout_ms: u32,
}

impl Default for Inspector {
	fn default() -> Self {
		Self { timeout_ms: 30_000 }
	}
}

impl Inspector {
	pub fn with_timeout(timeout: Duration) -> Result<Self, InspectError> {
		let millis: u128 = timeout.as_nanos().div_ceil(1_000_000);
		let timeout_ms: u32 = u32::try_from(millis).map_err(|_| InspectError::InvalidInput)?;
		if timeout_ms == 0 {
			return Err(InspectError::InvalidInput);
		}
		Ok(Self { timeout_ms })
	}

	/// Reads a local file or directory using the Go parser's existing safeguards.
	pub fn inspect(&self, path: &Path) -> Result<Report, InspectError> {
		let text: &str = path.to_str().ok_or(InspectError::NonUtf8Path)?;
		if text.is_empty() || text.len() > MAX_PATH_BYTES || text.contains('\0') {
			return Err(InspectError::InvalidInput);
		}
		let owned: String = text.to_owned();
		runtime::initialize();
		let json: String = InspectBridgeImpl::inspect_path(&owned, self.timeout_ms);
		decode_report(&json)
	}

	/// Inspects an archive or named descriptor; name follows the Go parser's path rules.
	pub fn inspect_bytes(&self, name: &str, bytes: &[u8]) -> Result<Report, InspectError> {
		if name.is_empty() || name.len() > MAX_NAME_BYTES || bytes.len() > MAX_INPUT_BYTES {
			return Err(InspectError::InvalidInput);
		}
		let owned_name: String = name.to_owned();
		let owned_bytes: Vec<u8> = bytes.to_vec();
		runtime::initialize();
		let json: String = InspectBridgeImpl::inspect_bytes(&owned_name, &owned_bytes, self.timeout_ms);
		decode_report(&json)
	}
}

pub fn inspect(path: &Path) -> Result<Report, InspectError> {
	Inspector::default().inspect(path)
}

pub fn inspect_bytes(name: &str, bytes: &[u8]) -> Result<Report, InspectError> {
	Inspector::default().inspect_bytes(name, bytes)
}

#[derive(Deserialize)]
struct Response {
	report: Option<Report>,
	error: Option<String>,
}

fn decode_report(json: &str) -> Result<Report, InspectError> {
	let response: Response = serde_json::from_str(json).map_err(InspectError::InvalidResponse)?;
	match (response.report, response.error) {
		(Some(report), None) if report.schema_version == 1 && report.document_type == "resource_report" => Ok(report),
		(None, Some(error)) => Err(match error.as_str() {
			"INVALID_INPUT" => InspectError::InvalidInput,
			"LIMIT_EXCEEDED" => InspectError::LimitExceeded,
			"CANCELLED" => InspectError::Cancelled,
			"TIMEOUT" => InspectError::Timeout,
			"RUNTIME_ERROR" => InspectError::Runtime,
			_ => InspectError::Protocol,
		}),
		_ => Err(InspectError::Protocol),
	}
}
