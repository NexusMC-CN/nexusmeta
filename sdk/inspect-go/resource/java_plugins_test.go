package resource

import (
	"encoding/json"
	"testing"
)

func TestVelocityDescriptorParser(t *testing.T) {
	value := map[string]any{
		"id": "example", "main": "org.example.Plugin", "name": "Example Proxy", "version": "1.2.3",
		"dependencies": []any{map[string]any{"id": "library", "optional": true}},
	}
	components, err := parseVelocityPlugin(value)
	if err != nil || len(components) != 1 {
		t.Fatalf("velocity descriptor rejected: %+v %v", components, err)
	}
	got := components[0]
	if got.GameID != "minecraft-java" || got.Loader != "velocity" || got.Kind != "plugin" || got.Environment != "server" || got.ID != "example" || got.Version != "1.2.3" || got.DisplayName != "Example Proxy" {
		t.Fatalf("wrong Velocity component: %+v", got)
	}
	if !json.Valid(got.Dependencies) || string(got.Dependencies) == "{}" {
		t.Fatalf("lost dependencies: %s", got.Dependencies)
	}
	if _, exists := got.Constraints["server_family"]; exists {
		t.Fatalf("invented proxy compatibility: %+v", got.Constraints)
	}
}

func TestVelocityDescriptorRejectsInvalidClaims(t *testing.T) {
	for _, value := range []any{
		map[string]any{"id": "example"},
		map[string]any{"id": "Bad ID", "main": "org.example.Plugin"},
		map[string]any{"id": "example", "main": "org.example.Plugin", "dependencies": []any{map[string]any{"id": "library", "optional": "yes"}}},
	} {
		if got, err := parseVelocityPlugin(value); err == nil {
			t.Fatalf("accepted invalid Velocity descriptor: %+v", got)
		}
	}
}

func TestBungeeDescriptorParser(t *testing.T) {
	value := map[string]any{"name": "ProxyTool", "main": "org.example.ProxyTool", "version": "2.0", "depends": []any{"ProtocolLib"}, "softDepends": []any{"Other"}}
	components, err := parseBungeePlugin(value)
	if err != nil || len(components) != 1 {
		t.Fatalf("bungee descriptor rejected: %+v %v", components, err)
	}
	got := components[0]
	if got.Loader != "bungeecord" || got.Kind != "plugin" || got.ID != "ProxyTool" || got.Version != "2.0" || got.Environment != "server" {
		t.Fatalf("wrong Bungee component: %+v", got)
	}
	if !json.Valid(got.Dependencies) || string(got.Dependencies) == "{}" {
		t.Fatalf("lost dependencies: %s", got.Dependencies)
	}
	if _, exists := got.Constraints["server_family"]; exists {
		t.Fatalf("invented Waterfall compatibility: %+v", got.Constraints)
	}
}

func TestBungeeDescriptorRejectsInvalidClaims(t *testing.T) {
	for _, value := range []any{
		map[string]any{"name": "ProxyTool", "version": "2.0"},
		map[string]any{"name": "ProxyTool", "main": "org.example.ProxyTool", "depends": []any{map[string]any{"id": "Other"}}},
	} {
		if got, err := parseBungeePlugin(value); err == nil {
			t.Fatalf("accepted invalid Bungee descriptor: %+v", got)
		}
	}
}

func TestFoliaDeclarationRemainsExplicitAndUnproven(t *testing.T) {
	for _, loader := range []string{"bukkit", "paper"} {
		base := map[string]any{"name": "Example", "main": "org.example.Plugin", "version": "1.0", "folia-supported": true}
		got, err := parsePlugin(loader, base)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s declaration rejected: %+v %v", loader, got, err)
		}
		if string(got[0].Constraints["folia_supported_declared"]) != "true" || got[0].Loader != loader {
			t.Fatalf("%s claim lost or misclassified: %+v", loader, got[0])
		}
		base["folia-supported"] = "true"
		if _, err := parsePlugin(loader, base); err == nil {
			t.Fatalf("%s accepted nonboolean Folia declaration", loader)
		}
	}
}
