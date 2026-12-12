package capture

import "testing"

func TestTextBodyTruncatedMultibyte(t *testing.T) {
	full := []byte("añ") // 'ñ' is 2 bytes
	cut := full[:2]      // splits the rune
	if s, bin := TextBody(cut, "text/plain", true); bin || s != "a" {
		t.Fatalf("truncated body = %q binary=%v, want \"a\" text", s, bin)
	}
	if _, bin := TextBody(cut, "text/plain", false); !bin {
		t.Fatal("a complete body with an invalid tail is binary")
	}
	if s, bin := TextBody([]byte("hello"), "text/plain", true); bin || s != "hello" {
		t.Fatalf("plain truncated ascii = %q %v", s, bin)
	}
	// Real binary data stays binary even when truncated.
	if _, bin := TextBody([]byte{0xff, 0xfe, 0x00, 0x80, 0x81}, "text/plain", true); !bin {
		t.Fatal("garbage must stay binary")
	}
}
