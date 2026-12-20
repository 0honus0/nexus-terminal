package integration_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

const appearanceBase = "/api/plugins/%40nexus-terminal%2Fworkspace/appearance"

type appearanceState struct {
	Version  int
	Settings struct {
		Enabled bool
		Preset  *string
		Fit     string
		Overlay float64
	}
	Image *struct {
		ID, Mime string
		Bytes    int
	}
	Presets []struct {
		ID, Name, HTML string
		Version        int
	}
}

func putWorkspaceImage(t *testing.T, c *device, body []byte, version, status int) appearanceState {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "PUT", c.host.origin+appearanceBase+"/image", bytes.NewReader(body))
	must(t, err)
	req.Header.Set("Origin", c.host.origin)
	req.Header.Set("If-Match", strconv.Itoa(version))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.http.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("PUT image: got %d, want %d", resp.StatusCode, status)
	}
	var state appearanceState
	if status == 200 {
		must(t, json.NewDecoder(resp.Body).Decode(&state))
	} else {
		var problem struct{ Code string }
		must(t, json.NewDecoder(resp.Body).Decode(&problem))
		if status == 409 && problem.Code != "WORKSPACE_CONFLICT" || status != 409 && problem.Code != "WORKSPACE_BACKGROUND_IMAGE_INVALID" {
			t.Fatalf("unexpected image problem: %s", problem.Code)
		}
	}
	return state
}

func checkWorkspaceImage(t *testing.T, c *device, id string, want []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", c.host.origin+appearanceBase+"/image/"+id, nil)
	must(t, err)
	req.Header.Set("Origin", c.host.origin)
	resp, err := c.http.Do(req)
	must(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	must(t, err)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("Cache-Control") != "no-store" || resp.ContentLength != int64(len(want)) || !bytes.Equal(data, want) {
		t.Fatalf("download: status %d type %s length %d received %d expected %d", resp.StatusCode, resp.Header.Get("Content-Type"), resp.ContentLength, len(data), len(want))
	}
}

// Exercise both inline and multi-chunk requests through the real native ABI.
// Installing via the local catalog also checks the workspace dependency graph.
func TestNativeWorkspaceAppearance(t *testing.T) {
	repo := packageRepository(t)
	dir := t.TempDir()
	var host hostProcess
	host.start(t, dir)
	var owner device
	owner.connect(t, &host, true)
	var source struct{ ID string }
	owner.call(t, "POST", marketBase+"/repositories", encode(t, map[string]string{"url": repo}), 201, &source)
	installPackage(t, &owner, source.ID, "@nexus-terminal/workspace")

	const prefsPath = "/api/plugins/%40nexus-terminal%2Fworkspace/catalog"
	var catalogState struct{ Preferences map[string]any }
	owner.call(t, "GET", prefsPath, "", 200, &catalogState)
	if catalogState.Preferences["version"] != float64(0) || catalogState.Preferences["localEcho"] != "auto" {
		t.Fatal("unexpected catalog defaults")
	}
	catalogState.Preferences["localEcho"] = "off"
	edit := encode(t, catalogState.Preferences)
	owner.call(t, "PUT", prefsPath+"/preferences", edit, 200, nil)
	owner.call(t, "PUT", prefsPath+"/preferences", edit, 409, nil)

	var initial appearanceState
	owner.call(t, "GET", appearanceBase, "", 200, &initial)
	if initial.Version != 0 || initial.Image != nil || initial.Settings.Enabled || initial.Settings.Fit != "cover" || initial.Settings.Overlay != 0.35 || initial.Presets == nil {
		t.Fatal("invalid appearance defaults")
	}
	putWorkspaceImage(t, &owner, []byte("unsupported"), 0, 400)
	var small bytes.Buffer
	must(t, png.Encode(&small, image.NewNRGBA(image.Rect(0, 0, 1, 1))))
	first := putWorkspaceImage(t, &owner, small.Bytes(), 0, 200)
	if first.Image == nil || first.Version != 1 || !first.Settings.Enabled {
		t.Fatal("first upload did not enable background")
	}
	checkWorkspaceImage(t, &owner, first.Image.ID, small.Bytes())
	putWorkspaceImage(t, &owner, small.Bytes(), 0, 409)
	oversized := make([]byte, (5<<20)+1)
	copy(oversized, small.Bytes())
	putWorkspaceImage(t, &owner, oversized, 1, 413)
	checkWorkspaceImage(t, &owner, first.Image.ID, small.Bytes())

	var large bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	must(t, encoder.Encode(&large, image.NewNRGBA(image.Rect(0, 0, 640, 640))))
	if large.Len() <= 1<<20 {
		t.Fatal("fixture must use streamed upload")
	}
	second := putWorkspaceImage(t, &owner, large.Bytes(), 1, 200)
	if second.Version != 2 || second.Image == nil || second.Image.ID == first.Image.ID || second.Image.Mime != "image/png" || second.Image.Bytes != large.Len() {
		t.Fatal("incorrect upload metadata")
	}
	must(t, uuid.Validate(second.Image.ID))
	owner.call(t, "GET", appearanceBase+"/image/"+first.Image.ID, "", 404, nil)
	checkWorkspaceImage(t, &owner, second.Image.ID, large.Bytes())

	var added appearanceState
	owner.call(t, "POST", appearanceBase+"/presets", `{"version":0,"value":{"name":"桌面","html":"<p>Sample</p>"}}`, 201, &added)
	if len(added.Presets) != 1 || added.Presets[0].HTML != "<p>Sample</p>" || added.Presets[0].Version != 1 || added.Version != 2 {
		t.Fatal("preset creation changed settings revision")
	}
	id := added.Presets[0].ID
	must(t, uuid.Validate(id))
	patch := `{"version":2,"value":{"fit":"contain","overlay":0.2,"preset":"` + id + `"}}`
	owner.call(t, "PATCH", appearanceBase+"/settings", patch, 200, nil)
	owner.call(t, "PATCH", appearanceBase+"/settings", patch, 409, nil)

	host.crash(t)
	host.start(t, dir)
	var restored device
	restored.connect(t, &host, false)
	catalogState.Preferences = nil
	restored.call(t, "GET", prefsPath, "", 200, &catalogState)
	if catalogState.Preferences["version"] != float64(1) || catalogState.Preferences["localEcho"] != "off" {
		t.Fatal("terminal preferences did not survive restart")
	}

	var saved appearanceState
	restored.call(t, "GET", appearanceBase, "", 200, &saved)
	if saved.Version != 3 || saved.Settings.Preset == nil || *saved.Settings.Preset != id || saved.Settings.Fit != "contain" || saved.Settings.Overlay != 0.2 || saved.Image == nil || saved.Image.ID != second.Image.ID {
		t.Fatal("settings did not survive restart")
	}
	checkWorkspaceImage(t, &restored, second.Image.ID, large.Bytes())
	var removed appearanceState
	restored.call(t, "DELETE", appearanceBase+"/presets/"+id+"?version=1", "", 200, &removed)
	if removed.Settings.Preset != nil || removed.Version != 4 || len(removed.Presets) != 0 {
		t.Fatal("selected preset remained after removal")
	}
	restored.call(t, "DELETE", appearanceBase+"/image?version=3", "", 409, nil)
	var cleared appearanceState
	restored.call(t, "DELETE", appearanceBase+"/image?version=4", "", 200, &cleared)
	if cleared.Image != nil || cleared.Version != 5 {
		t.Fatal("image remained after removal")
	}
	restored.call(t, "GET", appearanceBase+"/image/"+second.Image.ID, "", 404, nil)
}
