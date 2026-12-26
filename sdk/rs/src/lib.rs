//! Read and verify NexusMeta v1 HTTP and static snapshots.

mod catalog;
mod client;
mod error;
mod installation;
mod manifest;

pub use catalog::*;
pub use client::{Client, Snapshot};
pub use error::Error;
pub use installation::*;
pub use manifest::{
    CatalogRefresh, FileEntry, Manifest, ProviderState, ProviderStatus, RefreshMode, Source,
};
pub use nexusmeta_protocol::{Component, Descriptor, Diagnostic, Report};
