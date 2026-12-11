package translator

import (
	"strings"
	"testing"

	"9router/proxy/internal/imagehistory"
)

// TestResponsesToChatRequestTrimmedImageKeepsMarker is the end-to-end guard for
// the Responses lane: imagehistory trims an old `input_image` into an
// `input_text` marker, and that marker has to survive the Chat conversion as a
// text part. Before the fix the trim emitted a bare "text" block, which the
// conversion's default branch forwarded untouched — an invalid Responses part on
// a native upstream, and a dropped marker on a Chat-backed one.
func TestResponsesToChatRequestTrimmedImageKeepsMarker(t *testing.T) {
	body := []byte(`{
		"model":"gpt-5.6-luna",
		"input":[
			{"role":"user","content":[
				{"type":"input_text","text":"first"},
				{"type":"input_image","image_url":"data:image/png;base64,OLD"}
			]},
			{"role":"assistant","content":[{"type":"output_text","text":"seen"}]},
			{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,NEW"}]}
		]
	}`)

	trimmed := imagehistory.StripOldImages(body, 1)
	if strings.Contains(string(trimmed), "OLD") {
		t.Fatalf("old image survived the trim: %s", trimmed)
	}
	// The marker itself must be a part type the Responses wire defines. This is
	// the assertion that fails on the unfixed trim, which emitted a bare "text".
	if !strings.Contains(string(trimmed), `"input_text"`) {
		t.Fatalf("trim emitted no Responses text part: %s", trimmed)
	}
	if strings.Contains(string(trimmed), `{"text":"[image omitted: older turn]","type":"text"}`) {
		t.Fatalf("trim emitted an invalid bare text part: %s", trimmed)
	}

	result, err := ResponsesToChatRequest(trimmed)
	if err != nil {
		t.Fatalf("ResponsesToChatRequest() error = %v", err)
	}
	if !result.Converted {
		t.Fatalf("expected a converted body, got the input untouched")
	}
	out := string(result.Body)
	if !strings.Contains(out, "[image omitted: older turn]") {
		t.Errorf("trim marker missing from the converted body: %s", out)
	}
	// The marker must be a Chat text part, never a leftover Responses type.
	if strings.Contains(out, `"input_text"`) || strings.Contains(out, `"input_image"`) {
		t.Errorf("Responses part types leaked into the Chat body: %s", out)
	}
	// The image inside the kept window must still reach the upstream.
	if !strings.Contains(out, "NEW") {
		t.Errorf("kept image missing from the converted body: %s", out)
	}
}
