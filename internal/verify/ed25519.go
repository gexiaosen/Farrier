// SPDX-License-Identifier: GPL-3.0-or-later

// Package verify checks what Farrier downloads before it is installed.
package verify

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// VerifyEd25519 checks a Sparkle EdDSA signature. publicKey and signature
// are standard base64, as in Info.plist's SUPublicEDKey and an appcast
// enclosure's edSignature; data is the signed file itself. Both Sparkle 2
// and Farrier sign the archive bytes, not a hash of them.
func VerifyEd25519(publicKey, signature string, data []byte) error {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil {
		return fmt.Errorf("public key is not valid base64: %w", err)
	}
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("public key is %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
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
