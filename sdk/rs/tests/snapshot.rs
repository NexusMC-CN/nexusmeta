use std::io::{self, BufRead, BufReader, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::Duration;

use flate2::{write::GzEncoder, Compression};
use nexusmeta_client::{Client, Error};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};

const INDEX_PATH: &str = "/v1/index.json";
const SNAPSHOT_ID: &str = "b400624b1f78be6ea94d7bb2d89d4cbce7df051d4a531ce60e1ee549e75c7491";
const CATALOG_PATH: &str = "catalogs/minecraft.json";
const SOURCE_PATH: &str = "sources/minecraft/0.json";
const REPORT_ID: &str = "f8a752cf28cc70dc9989dc407ffee7b74e7cb460460d94adfc40f061a349877c";
const PLAN_ID: &str = "e2d99f6ef8ada7300930c18c5d663e656eaeca4aecb7299d96b3c21a7be81b55";
const INDEX: &[u8] = include_bytes!("../../npm/tests/fixtures/publisher/index.json");
const MANIFEST: &[u8] = include_bytes!("../../npm/tests/fixtures/publisher/manifest.json");
const CATALOG: &[u8] = include_bytes!("../../npm/tests/fixtures/publisher/file-0.json");
const SOURCE: &[u8] = include_bytes!("../../npm/tests/fixtures/publisher/file-1.json");
const REPORT: &[u8] = include_bytes!("../../npm/tests/fixtures/publisher/file-2.json");
const PLAN: &[u8] = include_bytes!("../../npm/tests/fixtures/publisher/file-3.json");

fn snapshot_path(file: &str) -> String {
    format!("/v1/snapshots/{SNAPSHOT_ID}/{file}")
}

fn fixture_response(request: &str) -> Response {
    if request == INDEX_PATH {
        return Response::Json(INDEX.to_vec());
    }
    for (path, body) in [
        ("manifest.json".to_owned(), MANIFEST),
        (CATALOG_PATH.to_owned(), CATALOG),
        (SOURCE_PATH.to_owned(), SOURCE),
        (format!("resources/{REPORT_ID}.json"), REPORT),
        (format!("installations/{PLAN_ID}.json"), PLAN),
    ] {
        if request == snapshot_path(&path) {
            return Response::Json(body.to_vec());
        }
    }
    Response::Missing
}

#[tokio::test]
async fn reads_go_publisher_snapshot_and_all_document_kinds() {
    let server = Server::start(fixture_response);
    let snapshot = server.client().open_snapshot().await.unwrap();
    assert_eq!(snapshot.id(), SNAPSHOT_ID);
    assert_eq!(snapshot.files().len(), 4);
    assert_eq!(snapshot.read(SOURCE_PATH).await.unwrap(), SOURCE);
    assert_eq!(snapshot.read(CATALOG_PATH).await.unwrap(), CATALOG);
    assert_eq!(
        snapshot
            .read(&format!("resources/{REPORT_ID}.json"))
            .await
            .unwrap(),
        REPORT
    );
    assert_eq!(
        snapshot
            .read(&format!("installations/{PLAN_ID}.json"))
            .await
            .unwrap(),
        PLAN
    );
    let catalog = snapshot.catalog("minecraft").await.unwrap();
    assert_eq!(catalog.game_versions.len(), 1);
    assert_eq!(catalog.game_versions[0].id, "1.21");
    assert!(catalog.loader_versions.is_empty());

    let report = snapshot.resource_report(REPORT_ID).await.unwrap();
    assert_eq!(report.components.len(), 1);
    assert_eq!(report.components[0].id.as_deref(), Some("client_fixture"));

    let plan = snapshot.installation_plan(PLAN_ID).await.unwrap();
    assert_eq!(plan.game_version, "1.21");
    assert_eq!(plan.launch.mode, "client");
    assert!(plan.launch.game_arguments.is_empty());
    assert!(plan.launch.jvm_arguments.is_empty());
}

#[tokio::test]
async fn opened_snapshot_reads_from_its_pinned_path_even_if_index_disappears() {
    let index_removed = Arc::new(AtomicBool::new(false));
    let server = Server::start({
        let index_removed = Arc::clone(&index_removed);
        move |path| {
            if path == INDEX_PATH && index_removed.load(Ordering::SeqCst) {
                return Response::Missing;
            }
            fixture_response(path)
        }
    });
    let client = server.client();
    let snapshot = client.open_snapshot().await.unwrap();
    index_removed.store(true, Ordering::SeqCst);
    assert!(matches!(
        client.open_snapshot().await,
        Err(Error::HttpStatus(404))
    ));
    assert_eq!(snapshot.read(CATALOG_PATH).await.unwrap(), CATALOG);
    assert_eq!(snapshot.id(), SNAPSHOT_ID);
    assert_eq!(
        server.requests(),
        [
            INDEX_PATH.to_owned(),
            snapshot_path("manifest.json"),
            INDEX_PATH.to_owned(),
            snapshot_path(CATALOG_PATH),
        ]
    );
}

#[tokio::test]
async fn rejects_valid_json_manifest_when_raw_hash_changes() {
    let server = Server::start(|path| {
        if path == snapshot_path("manifest.json") {
            let mut body = MANIFEST.to_vec();
            body.push(b' ');
            return Response::Json(body);
        }
        fixture_response(path)
    });
    assert!(matches!(
        server.client().open_snapshot().await,
        Err(Error::Integrity)
    ));
}

#[tokio::test]
async fn rejects_same_length_file_when_hash_changes() {
    let server = Server::start(|path| {
        if path == snapshot_path(CATALOG_PATH) {
            let mut body = CATALOG.to_vec();
            *body.last_mut().unwrap() = b' ';
            return Response::Json(body);
        }
        fixture_response(path)
    });
    let snapshot = server.client().open_snapshot().await.unwrap();
    assert!(matches!(
        snapshot.read(CATALOG_PATH).await,
        Err(Error::Integrity)
    ));
}

#[tokio::test]
async fn limits_streamed_responses_without_content_length() {
    let oversized_index = Server::start(|_| Response::Chunked(vec![b' '; 64 * 1024 + 1]));
    assert!(matches!(
        oversized_index.client().open_snapshot().await,
        Err(Error::LimitExceeded)
    ));

    let oversized_file = Server::start(|path| {
        if path == snapshot_path(CATALOG_PATH) {
            return Response::Chunked(vec![b' '; CATALOG.len() + 1]);
        }
        fixture_response(path)
    });
    let snapshot = oversized_file.client().open_snapshot().await.unwrap();
    assert!(matches!(
        snapshot.read(CATALOG_PATH).await,
        Err(Error::LimitExceeded)
    ));
}

fn gzip(bytes: &[u8]) -> Vec<u8> {
    let mut encoder = GzEncoder::new(Vec::new(), Compression::default());
    encoder.write_all(bytes).unwrap();
    encoder.finish().unwrap()
}

#[tokio::test]
async fn accepts_gzip_transfer_larger_than_verified_file_size() {
    let wire = gzip(SOURCE);
    assert!(wire.len() > SOURCE.len());
    let server = Server::start(move |path| {
        if path == snapshot_path(SOURCE_PATH) {
            return Response::Gzip(wire.clone());
        }
        fixture_response(path)
    });
    let snapshot = server.client().open_snapshot().await.unwrap();
    assert_eq!(snapshot.read(SOURCE_PATH).await.unwrap(), SOURCE);
}

#[tokio::test]
async fn limits_decoded_gzip_bytes_when_transfer_size_fits() {
    let wire = gzip(&vec![b' '; CATALOG.len() + 4096]);
    assert!(wire.len() < CATALOG.len());
    let server = Server::start(move |path| {
        if path == snapshot_path(CATALOG_PATH) {
            return Response::Gzip(wire.clone());
        }
        fixture_response(path)
    });
    let snapshot = server.client().open_snapshot().await.unwrap();
    assert!(matches!(
        snapshot.read(CATALOG_PATH).await,
        Err(Error::LimitExceeded)
    ));
}

fn serve_manifest(manifest: &Value) -> Server {
    let body = serde_json::to_vec(manifest).unwrap();
    let id = format!("{:x}", Sha256::digest(&body));
    let manifest_path = format!("/v1/snapshots/{id}/manifest.json");
    let index = serde_json::to_vec(&json!({
        "schemaVersion": 1,
        "snapshotId": id,
        "manifestUrl": manifest_path,
        "publishedAt": "2026-10-31T00:00:00Z",
    }))
    .unwrap();
    Server::start(move |path| {
        if path == INDEX_PATH {
            Response::Json(index.clone())
        } else if path == manifest_path {
            Response::Json(body.clone())
        } else {
            Response::Missing
        }
    })
}

#[tokio::test]
async fn rejects_explicit_null_provenance_but_accepts_omitted_fields() {
    let mut manifest: Value = serde_json::from_slice(MANIFEST).unwrap();
    let missing = json!({"provider": "fabric", "state": "missing"});
    manifest["providers"] = json!([missing]);
    let server = serve_manifest(&manifest);
    assert!(server.client().open_snapshot().await.is_ok());

    let refreshed = json!({
        "provider": "minecraft",
        "state": "refreshed",
        "sourceFetchedAt": "2026-10-31T00:00:00Z",
    });
    for (mut status, field) in [
        (missing.clone(), "originSnapshotId"),
        (missing, "sourceFetchedAt"),
        (refreshed, "originSnapshotId"),
    ] {
        status[field] = Value::Null;
        manifest["providers"] = json!([status]);
        let server = serve_manifest(&manifest);
        assert!(server.client().open_snapshot().await.is_err(), "{field}");
    }
}

#[tokio::test]
async fn rejects_unlisted_manifest_paths_and_duplicate_file_entries() {
    let manifest: Value = serde_json::from_slice(MANIFEST).unwrap();
    let mut invalid_path = manifest.clone();
    invalid_path["files"][0]["path"] = json!("unexpected/minecraft.json");
    let mut duplicate_path = manifest;
    let entry = duplicate_path["files"][0].clone();
    duplicate_path["files"].as_array_mut().unwrap().push(entry);

    for invalid in [invalid_path, duplicate_path] {
        let server = serve_manifest(&invalid);
        assert!(matches!(
            server.client().open_snapshot().await,
            Err(Error::InvalidDocument(_))
        ));
    }
}

#[tokio::test]
async fn rejects_redirect_without_requesting_destination() {
    let server = Server::start(|path| match path {
        INDEX_PATH => Response::Redirect,
        "/other-index.json" => Response::Json(INDEX.to_vec()),
        _ => fixture_response(path),
    });
    assert!(matches!(
        server.client().open_snapshot().await,
        Err(Error::HttpStatus(302))
    ));
    assert_eq!(server.requests(), [INDEX_PATH]);
}

#[tokio::test]
async fn rejects_unlisted_or_invalid_paths_without_requesting_them() {
    let server = Server::start(fixture_response);
    let snapshot = server.client().open_snapshot().await.unwrap();
    assert!(matches!(
        snapshot.read("catalogs/absent.json").await,
        Err(Error::NotListed)
    ));
    assert!(snapshot.read("/catalogs/minecraft.json").await.is_err());
    assert!(snapshot.catalog("minecraft.json").await.is_err());
    assert!(snapshot.resource_report("wrong-format").await.is_err());
    assert!(snapshot.installation_plan("wrong-format").await.is_err());
    assert_eq!(
        server.requests(),
        [INDEX_PATH.to_owned(), snapshot_path("manifest.json")]
    );
}

#[test]
fn base_url_must_be_an_http_origin() {
    for invalid in [
        "ftp://example.com",
        "https://example.com/prefix",
        "https://example.com/?query=yes",
        "https://example.com/#fragment",
        "https://user@example.com",
    ] {
        assert!(
            matches!(Client::new(invalid), Err(Error::InvalidBaseUrl)),
            "{invalid}"
        );
    }
}

struct Server {
    addr: SocketAddr,
    stop: Arc<AtomicBool>,
    requests: Arc<Mutex<Vec<String>>>,
    worker: Option<JoinHandle<()>>,
}

impl Server {
    fn start(respond: impl Fn(&str) -> Response + Send + 'static) -> Self {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let stop = Arc::new(AtomicBool::new(false));
        let requests = Arc::new(Mutex::new(Vec::new()));
        let worker = {
            let stop = Arc::clone(&stop);
            let requests = Arc::clone(&requests);
            thread::spawn(move || {
                for connection in listener.incoming() {
                    if stop.load(Ordering::SeqCst) {
                        break;
                    }
                    let mut stream = connection.unwrap();
                    let path = request_path(&stream).unwrap();
                    requests.lock().unwrap().push(path.clone());
                    // Clients may close the connection immediately when the response exceeds a limit.
                    let _ = respond(&path).write_to(&mut stream);
                }
            })
        };
        Self {
            addr,
            stop,
            requests,
            worker: Some(worker),
        }
    }

    fn client(&self) -> Client {
        Client::new(&format!("http://{}", self.addr)).unwrap()
    }

    fn requests(&self) -> Vec<String> {
        self.requests.lock().unwrap().clone()
    }
}

impl Drop for Server {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::SeqCst);
        let _ = TcpStream::connect_timeout(&self.addr, Duration::from_secs(1));
        if let Some(worker) = self.worker.take() {
            let result = worker.join();
            if !thread::panicking() {
                result.unwrap();
            }
        }
    }
}

fn request_path(stream: &TcpStream) -> io::Result<String> {
    let timeout = Some(Duration::from_secs(5));
    stream.set_read_timeout(timeout)?;
    stream.set_write_timeout(timeout)?;
    let mut reader = BufReader::new(stream);
    let mut request = String::new();
    reader.read_line(&mut request)?;
    let path = request.split_ascii_whitespace().nth(1).unwrap().to_owned();
    while !request.is_empty() && request != "\r\n" {
        request.clear();
        reader.read_line(&mut request)?;
    }
    Ok(path)
}

enum Response {
    Json(Vec<u8>),
    Gzip(Vec<u8>),
    Chunked(Vec<u8>),
    Redirect,
    Missing,
}

impl Response {
    fn write_to(self, stream: &mut TcpStream) -> io::Result<()> {
        match self {
            Self::Json(body) => {
                write!(stream, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n", body.len())?;
                stream.write_all(&body)
            }
            Self::Gzip(body) => {
                write!(stream, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Encoding: gzip\r\nContent-Length: {}\r\nConnection: close\r\n\r\n", body.len())?;
                stream.write_all(&body)
            }
            Self::Chunked(body) => {
                stream.write_all(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n")?;
                for chunk in body.chunks(16 * 1024) {
                    write!(stream, "{:x}\r\n", chunk.len())?;
                    stream.write_all(chunk)?;
                    stream.write_all(b"\r\n")?;
                }
                stream.write_all(b"0\r\n\r\n")
            }
            Self::Redirect => stream.write_all(b"HTTP/1.1 302 Found\r\nLocation: /other-index.json\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"),
            Self::Missing => stream.write_all(b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"),
        }
    }
}
