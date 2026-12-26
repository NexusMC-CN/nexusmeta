use super::*;
use serde_json::{json, Value};

const PUBLISHER_REPORT: &str = include_str!("../../../npm/tests/fixtures/publisher/file-2.json");

#[test]
fn decodes_go_publisher_report() {
    let report: Report = serde_json::from_str(PUBLISHER_REPORT).unwrap();
    assert_eq!(report.schema_version, 1);
    assert_eq!(report.document_type, "resource_report");
    assert_eq!(report.components[0].id.as_deref(), Some("client_fixture"));
    assert_eq!(report.descriptors[0].format, "fabric");
}

#[test]
fn preserves_new_component_metadata_and_accepts_go_null_constraints() {
    let mut wire: Value = serde_json::from_str(PUBLISHER_REPORT).unwrap();
    wire["components"][0]["constraints"] = Value::Null;
    wire["components"][0]["metadata"] = json!({"authors": ["Fixture Author"]});
    let report: Report = serde_json::from_value(wire).unwrap();
    assert!(report.components[0].constraints.is_empty());
    assert_eq!(
        serde_json::to_value(report).unwrap()["components"][0]["metadata"]["authors"],
        json!(["Fixture Author"])
    );
}

#[test]
fn decodes_null_lists_in_unrecognized_reports() {
    let wire = json!({
        "schema_version": 1,
        "document_type": "resource_report",
        "input_sha256": "849af5572b06c1d17de5af37938813288754aee173aeaf9e539158140201a943a",
        "input_size": 1,
        "status": "unrecognized",
        "components": null,
        "descriptors": null,
        "diagnostics": null
    });
    let report: Report = serde_json::from_value(wire).unwrap();
    assert!(
        report.components.is_empty()
            && report.descriptors.is_empty()
            && report.diagnostics.is_empty()
    );
}
