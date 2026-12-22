// SPDX-License-Identifier: MIT

// Package manifest builds and signs the client-facing manifest (spec section 6).
package manifest

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Imposter/hangar/internal/jcs"
)

// Manifest is the document a client fetches. Install manifests (section 13.4) add the
// last three fields.
type Manifest struct {
	Product     string            `json:"product"`
	Channel     string            `json:"channel"`
	Platform    string            `json:"platform"`
	Version     string            `json:"version"`
	URL         string            `json:"url"`
	Name        string            `json:"name"`
	ContentType string            `json:"content_type,omitempty"`
	Size        int64             `json:"size"`
	SHA256      string            `json:"sha256"`
	Requires    map[string]string `json:"requires,omitempty"`
	ReleasedAt  string            `json:"released_at,omitempty"`
	NotesURL    string            `json:"notes_url,omitempty"`
	Notes       string            `json:"notes,omitempty"`

	InstallChannel string `json:"install_channel,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
	Downgrade      bool   `json:"downgrade,omitempty"`

	Sig string `json:"sig,omitempty"`
	Kid string `json:"kid,omitempty"`
}

// FormatTime is how manifests write times: RFC 3339, UTC, whole seconds.
func FormatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Canonical is the RFC 8785 form of m without sig and kid: the signed bytes.
func Canonical(m Manifest) ([]byte, error) {
	m.Sig, m.Kid = "", ""
	return jcs.Marshal(m)
}

// Encode returns the body served for m: its canonical JSON, signed when s is not nil.
func Encode(m Manifest, s *Signer) ([]byte, error) {
	if s != nil {
		c, err := Canonical(m)
		if err != nil {
			return nil, err
		}
		m.Sig = base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.priv, c))
		m.Kid = s.Kid
	}
	return jcs.Marshal(m)
}

// ETag is the entity tag of a served body.
func ETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// Verify checks a served manifest's signature with a public key: what a client does.
func Verify(body []byte, pub ed25519.PublicKey) error {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return err
	}
	sig, _ := raw["sig"].(string)
	if sig == "" {
		return errors.New("manifest is not signed")
	}
	delete(raw, "sig")
	delete(raw, "kid")
	b, _ := json.Marshal(raw)
	c, err := jcs.Transform(b)
	if err != nil {
		return err
	}
	s, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, c, s) {
		return errors.New("bad manifest signature")
	}
	return nil
}

// Signer signs manifests with an Ed25519 key.
type Signer struct {
	Kid  string
	priv ed25519.PrivateKey
}

// NewSigner makes a signer from a key. kid "": derived from the public key.
func NewSigner(priv ed25519.PrivateKey, kid string) *Signer {
	if kid == "" {
		kid = DefaultKid(priv.Public().(ed25519.PublicKey))
	}
	return &Signer{Kid: kid, priv: priv}
}

// LoadSigner reads a PEM PKCS#8 Ed25519 private key.
func LoadSigner(path, kid string) (*Signer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("%s: no PEM block", path)
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s: not an Ed25519 key", path)
	}
	return NewSigner(priv, kid), nil
}

// EncodePrivateKey is the PEM form LoadSigner reads.
func EncodePrivateKey(priv ed25519.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// DefaultKid names a key by its public key's SHA-256: the first 8 bytes, base64url.
func DefaultKid(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

// Public is the signer's public key.
func (s *Signer) Public() ed25519.PublicKey { return s.priv.Public().(ed25519.PublicKey) }

// Key is an entry of /v1/keys.
type Key struct {
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	X   string `json:"x"`
}

// JWK is the signer's key as a /v1/keys entry.
func (s *Signer) JWK() Key {
	return Key{Kid: s.Kid, Alg: "Ed25519", X: base64.RawURLEncoding.EncodeToString(s.Public())}
}

var (
	reFence    = regexp.MustCompile("(?m)^\\s*(```|~~~).*$")
	reImage    = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reLink     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reRefLink  = regexp.MustCompile(`\[([^\]]*)\]\[[^\]]*\]`)
	reRefDef   = regexp.MustCompile(`(?m)^\s*\[[^\]]+\]:\s*\S+.*$`)
	reHTML     = regexp.MustCompile(`<[^>]+>`)
	reHeading  = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s*`)
	reQuote    = regexp.MustCompile(`(?m)^\s{0,3}>\s?`)
	reList     = regexp.MustCompile(`(?m)^\s*([-*+]|\d+[.)])\s+(\[[ xX]\]\s+)?`)
	reRule     = regexp.MustCompile(`(?m)^\s*([-*_]\s*){3,}$`)
	reEmphasis = regexp.MustCompile(`(\*\*|__|\*|_|~~|` + "`" + `)`)
	reSpace    = regexp.MustCompile(`\s+`)
)

// Summary is the manifest's "notes": the first max characters of the notes with the
// Markdown taken out, on one line.
func Summary(md string, max int) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	s = reFence.ReplaceAllString(s, "")
	s = reRefDef.ReplaceAllString(s, "")
	s = reImage.ReplaceAllString(s, "$1")
	s = reLink.ReplaceAllString(s, "$1")
	s = reRefLink.ReplaceAllString(s, "$1")
	s = reHTML.ReplaceAllString(s, "")
	s = reRule.ReplaceAllString(s, "")
	s = reHeading.ReplaceAllString(s, "")
	s = reQuote.ReplaceAllString(s, "")
	s = reList.ReplaceAllString(s, "")
	s = reEmphasis.ReplaceAllString(s, "")
	s = strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	cut := string(r[:max-1])
	if i := strings.LastIndexByte(cut, ' '); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}
