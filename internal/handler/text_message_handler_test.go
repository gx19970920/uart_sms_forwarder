package handler

import (
	"net/url"
	"testing"
)

func TestPeerPathUnescapePreservesPlus(t *testing.T) {
	raw := "+447700900123"
	got, err := url.PathUnescape(raw)
	if err != nil {
		t.Fatalf("PathUnescape failed: %v", err)
	}
	if got != raw {
		t.Fatalf("expected %q, got %q", raw, got)
	}

	encoded := "%2B447700900123"
	gotEncoded, err := url.PathUnescape(encoded)
	if err != nil {
		t.Fatalf("PathUnescape failed: %v", err)
	}
	if gotEncoded != raw {
		t.Fatalf("expected %q, got %q", raw, gotEncoded)
	}
}
