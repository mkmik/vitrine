package main

import (
	"strings"
	"testing"
)

// A page that may have a place for its comments gets the script for it in the
// viewer, and elsewhere a rule that hides the empty place.
func TestPlaceJS(t *testing.T) {
	const has, none = `<p><Live-Comments layout="margin"></Live-Comments>`, `<p>live comments`
	if got := placeJS(has, "frame", false); !strings.Contains(got, "vitrine-space") || strings.Count(got, "</script>") != 1 {
		t.Errorf("in the viewer: %.80q", got)
	}
	if got := placeJS(none, "frame", true); got == "" {
		t.Error("a page with files: one of them may make the element")
	}
	if got := placeJS(has, "raw", false); got != placeNone {
		t.Errorf("the bare page: %.80q", got)
	}
	for _, mode := range []string{"frame", "raw"} {
		if got := placeJS(none, mode, false); got != "" {
			t.Errorf("%s, a page without: %.80q", mode, got)
		}
	}
	for _, topic := range guideTopics {
		if strings.HasPrefix(guideText(topic, &Config{}), "unknown topic") {
			t.Errorf("guide topic %s has no text", topic)
		}
	}
}
