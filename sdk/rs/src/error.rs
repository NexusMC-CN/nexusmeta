use std::{error, fmt};

/// Errors returned by the NexusMeta snapshot client.
#[derive(Debug)]
#[non_exhaustive]
pub enum Error {
    InvalidBaseUrl,
    InvalidDocument(&'static str),
    LimitExceeded,
    Integrity,
    NotListed,
    HttpStatus(u16),
    Transport(reqwest::Error),
    Json(serde_json::Error),
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::InvalidBaseUrl => f.write_str("expected an HTTP(S) origin"),
            Self::InvalidDocument(kind) => write!(f, "invalid {kind}"),
            Self::LimitExceeded => f.write_str("snapshot size or entry limit exceeded"),
            Self::Integrity => f.write_str("snapshot size or digest mismatch"),
            Self::NotListed => f.write_str("file is not listed in this snapshot"),
            Self::HttpStatus(status) => write!(f, "unexpected HTTP status {status}"),
            Self::Transport(error) => write!(f, "snapshot request failed: {error}"),
            Self::Json(error) => write!(f, "invalid snapshot JSON: {error}"),
        }
    }
}

impl error::Error for Error {
    fn source(&self) -> Option<&(dyn error::Error + 'static)> {
        match self {
            Self::Transport(error) => Some(error),
            Self::Json(error) => Some(error),
            _ => None,
        }
    }
}

impl From<reqwest::Error> for Error {
    fn from(error: reqwest::Error) -> Self {
        Self::Transport(error.without_url())
    }
}

impl From<serde_json::Error> for Error {
    fn from(error: serde_json::Error) -> Self {
        Self::Json(error)
    }
}
