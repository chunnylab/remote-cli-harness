package main

import (
	"strings"
	"testing"
)

func TestEncodeQRAndRenderTerminalQR(t *testing.T) {
	uri := "otpauth://totp/remote-cli-harness?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=remote-cli-harness"
	m, err := encodeQR(uri)
	if err != nil {
		t.Fatalf("encodeQR failed: %v", err)
	}
	if len(m) != 37 {
		t.Fatalf("expected version 5 (37x37) for 98-byte URI, got %dx%d", len(m), len(m))
	}
	// Top-left finder outer border and center must be dark; dark module (8, n-8) must be dark.
	if !m[0][0] || !m[3][3] || m[1][1] || !m[len(m)-8][8] {
		t.Fatalf("invalid finder or dark module in QR matrix")
	}

	rendered, err := renderTerminalQR(uri)
	if err != nil {
		t.Fatalf("renderTerminalQR failed: %v", err)
	}
	lines := strings.Split(rendered, "\n")
	// 37 modules + 4 quiet-zone modules = 41 rows -> ceil(41/2) = 21 terminal lines.
	if len(lines) != 21 {
		t.Fatalf("expected 21 rendered lines, got %d", len(lines))
	}
	// First line is pure quiet zone (41 light modules).
	if !strings.Contains(lines[0], strings.Repeat("█", 41)) {
		t.Fatalf("expected full quiet zone on top row, got %q", lines[0])
	}
}
