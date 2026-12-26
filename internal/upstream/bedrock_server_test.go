package upstream

import (
	"context"
	"net/http"
	"testing"

	"nexusmc.local/nexusmeta/internal/catalog"
)

const bedrockLinksFixture = `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"},{"downloadType":"serverBedrockLinux","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.61.1.zip"},{"downloadType":"serverBedrockPreviewWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win-preview/bedrock-server-1.26.70.22.zip"},{"downloadType":"serverBedrockPreviewLinux","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-linux-preview/bedrock-server-1.26.70.22.zip"},{"downloadType":"serverJar","downloadUrl":"https://piston-data.mojang.com/server.jar"}]}}`

func bedrockFixture(body string) *Fetcher {
	f := newFixtures()
	f.responses["net-secondary.web.minecraft-services.net/api/v1.0/download/links"] = fixture{200, "application/json", body}
	return &Fetcher{Client: &http.Client{Transport: f}}
}

func TestBedrockServerUsesOnlyExplicitCurrentOfficialLinks(t *testing.T) {
	b, err := bedrockFixture(bedrockLinksFixture).bedrockServer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if b.Catalog.Provider != "bedrock-server" || b.Catalog.GameID != catalog.BedrockGameID || b.Catalog.Coverage != "current_only" || b.Catalog.Latest != nil {
		t.Fatalf("directory identity: %+v", b.Catalog)
	}
	if len(b.Catalog.GameVersions) != 2 || b.Catalog.GameVersions[0].ID != "1.26.61.1" || b.Catalog.GameVersions[1].ID != "1.26.70.22" {
		t.Fatalf("versions: %+v", b.Catalog.GameVersions)
	}
	if got := b.Catalog.GameVersions[0].Downloads; len(got) != 2 || got[0].Channel != "release" || got[0].Platform != "linux" || got[1].Channel != "release" || got[1].Platform != "windows" {
		t.Fatalf("release links: %+v", got)
	}
	if got := b.Catalog.GameVersions[1].Downloads; len(got) != 2 || got[0].Channel != "preview" || got[0].Platform != "linux" || got[1].Channel != "preview" || got[1].Platform != "windows" {
		t.Fatalf("preview links: %+v", got)
	}
	if len(b.Sources) != 1 || b.Sources[0].URL != bedrockServerURL || string(b.Sources[0].Body) != bedrockLinksFixture {
		t.Fatalf("source: %+v", b.Sources)
	}
	if err := catalog.Validate(b); err != nil {
		t.Fatalf("invalid catalog: %v", err)
	}
}

func TestBedrockServerKeepsDifferentPlatformVersionsSeparate(t *testing.T) {
	body := `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"},{"downloadType":"serverBedrockLinux","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.1.zip"}]}}`
	b, err := bedrockFixture(body).bedrockServer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Catalog.GameVersions) != 2 || b.Catalog.GameVersions[0].ID != "1.26.60.1" || b.Catalog.GameVersions[1].ID != "1.26.61.1" {
		t.Fatalf("platform versions guessed equal: %+v", b.Catalog.GameVersions)
	}
}

func TestBedrockServerKeepsChannelsOnOneLiteralVersion(t *testing.T) {
	body := `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"},{"downloadType":"serverBedrockPreviewLinux","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-linux-preview/bedrock-server-1.26.61.1.zip"}]}}`
	b, err := bedrockFixture(body).bedrockServer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Catalog.GameVersions) != 1 {
		t.Fatalf("same version split: %+v", b.Catalog.GameVersions)
	}
	got := b.Catalog.GameVersions[0].Downloads
	if len(got) != 2 || got[0].Channel != "preview" || got[0].Platform != "linux" || got[1].Channel != "release" || got[1].Platform != "windows" {
		t.Fatalf("channel evidence lost: %+v", got)
	}
}

func TestBedrockServerRejectsAmbiguousOrUntrustedLinks(t *testing.T) {
	for name, body := range map[string]string{
		"empty":                     `{"result":{"links":[{"downloadType":"serverJar","downloadUrl":"https://piston-data.mojang.com/server.jar"}]}}`,
		"duplicate":                 `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"},{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"}]}}`,
		"untrusted host":            `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://example.com/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip"}]}}`,
		"trailing empty query":      `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.61.1.zip?"}]}}`,
		"mismatched platform":       `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.61.1.zip"}]}}`,
		"unrecognized bedrock type": `{"result":{"links":[{"downloadType":"serverBedrockMac","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-mac/bedrock-server-1.26.61.1.zip"}]}}`,
		"bad version":               `{"result":{"links":[{"downloadType":"serverBedrockWindows","downloadUrl":"https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-current.zip"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := bedrockFixture(body).bedrockServer(context.Background()); err == nil {
				t.Fatal("accepted unsupported Bedrock links")
			}
		})
	}
}
