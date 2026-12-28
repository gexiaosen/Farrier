// SPDX-License-Identifier: GPL-3.0-or-later

package verify

import (
	"encoding/base64"
	"encoding/hex"
	"testing"
)

// RFC 8032, section 7.1, TEST 2: a fixed vector so the test does not depend
// on a freshly generated key.
const (
	rfcPublicKey = "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"
	rfcSignature = "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da" +
		"085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00"
	rfcMessage = "72"
)

func b64hex(t *testing.T, s string) string {
	t.Helper()
	raw, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestVerifyEd25519(t *testing.T) {
	pub := b64hex(t, rfcPublicKey)
	sig := b64hex(t, rfcSignature)
	msg, err := hex.DecodeString(rfcMessage) // RFC 8032 gives the message in hex: one byte 0x72
	if err != nil {
		t.Fatal(err)
	}
	tampered, err := hex.DecodeString("73")
	if err != nil {
		t.Fatal(err)
	}

	if err := VerifyEd25519(pub, sig, msg); err != nil {
		t.Fatalf("RFC 8032 vector rejected: %v", err)
	}
	if err := VerifyEd25519(rfcPublicKey, sig, msg); err != nil {
		t.Fatalf("hex public key rejected: %v", err)
	}
	// Wrapped in whitespace, as XML text or a plist value may be.
	if err := VerifyEd25519(" "+pub+"\n", "\t"+sig+" ", msg); err != nil {
		t.Errorf("padded base64 rejected: %v", err)
	}
	if err := VerifyEd25519(pub, sig, tampered); err == nil {
		t.Error("tampered message verified")
	}
	// Another key (RFC 8032 TEST 1 public key) must not verify TEST 2's signature.
	otherPub := b64hex(t, "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a")
	if err := VerifyEd25519(otherPub, sig, msg); err == nil {
		t.Error("signature verified with the wrong key")
	}
}

func TestVerifyEd25519RejectsBadInput(t *testing.T) {
	pub := b64hex(t, rfcPublicKey)
	sig := b64hex(t, rfcSignature)
	tests := []struct {
		name, pub, sig string
	}{
		{"empty public key", "", sig},
		{"public key not base64", "not base64!", sig},
		{"public key too short", base64.StdEncoding.EncodeToString([]byte("short")), sig},
		{"empty signature", pub, ""},
		{"signature not base64", pub, "not base64!"},
		{"signature too short", pub, base64.StdEncoding.EncodeToString([]byte("short"))},
	}
	for _, tt := range tests {
		if err := VerifyEd25519(tt.pub, tt.sig, []byte(rfcMessage)); err == nil {
			t.Errorf("%s: accepted", tt.name)
		}
	}
	if err := VerifyEd25519(pub, sig, nil); err == nil {
		t.Error("empty data verified against a signature for another message")
	}
}
