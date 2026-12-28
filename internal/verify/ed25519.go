// SPDX-License-Identifier: GPL-3.0-or-later

// Package verify checks what Farrier downloads before it is installed.
package verify

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// VerifyEd25519 checks a Sparkle EdDSA signature. publicKey and signature
// are standard base64, as in Info.plist's SUPublicEDKey and an appcast
// enclosure's edSignature; data is the signed file itself. Both Sparkle 2
// and Farrier sign the archive bytes, not a hash of them.
func VerifyEd25519(publicKey, signature string, data []byte) error {
	pub, err := decodeEd25519Key(publicKey)
	if err != nil {
		return err
	}
	sig, err := decodeBase64(strings.TrimSpace(signature))
	if err != nil {
		return fmt.Errorf("signature is not valid base64: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("signature is %d bytes, want %d", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
		return errors.New("signature does not match")
	}
	return nil
}

func decodeEd25519Key(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if b, err := hex.DecodeString(raw); err == nil && len(b) == ed25519.PublicKeySize {
		return b, nil
	}
	pub, err := decodeBase64(raw)
	if err != nil {
		return nil, fmt.Errorf("public key is not valid base64: %w", err)
	}
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key is %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	return pub, nil
}

func decodeBase64(raw string) ([]byte, error) {
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		var b []byte
		if b, err = enc.DecodeString(raw); err == nil {
			return b, nil
		}
	}
	return nil, err
}
