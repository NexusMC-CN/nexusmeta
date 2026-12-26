use std::{error::Error, fmt};

#[derive(Debug)]
pub enum InspectError {
	InvalidInput,
	LimitExceeded,
	Cancelled,
	Timeout,
	Runtime,
	NonUtf8Path,
	InvalidResponse(serde_json::Error),
	Protocol,
}

impl fmt::Display for InspectError {
	fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
		match self {
			Self::InvalidInput => formatter.write_str("invalid or oversized input"),
			Self::LimitExceeded => formatter.write_str("resource inspection limit exceeded"),
			Self::Cancelled => formatter.write_str("inspection cancelled"),
			Self::Timeout => formatter.write_str("inspection deadline exceeded"),
			Self::Runtime => formatter.write_str("Go bridge runtime error"),
			Self::NonUtf8Path => formatter.write_str("the bridge requires a UTF-8 path"),
			Self::InvalidResponse(error) => write!(formatter, "invalid bridge JSON: {error}"),
			Self::Protocol => formatter.write_str("unexpected bridge response or report schema"),
		}
	}
}

impl Error for InspectError {
	fn source(&self) -> Option<&(dyn Error + 'static)> {
		match self {
			Self::InvalidResponse(error) => Some(error),
			_ => None,
		}
	}
}
