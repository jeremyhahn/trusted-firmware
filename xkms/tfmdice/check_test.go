// SPDX-License-Identifier: AGPL-3.0-or-later
// SPDX-License-Identifier: commercial

package tfmdice

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeremyhahn/go-xkms/pkg/attestation/dice"
)

// The fixed values the QEMU gate's non-secure check uses.
func seq(start byte) []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = start + byte(i)
	}
	return b
}

func pub64(t *testing.T, k *ecdsa.PublicKey) []byte {
	t.Helper()
	b, err := k.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return b[1:]
}

func genKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// The validity window the partition's alias certificate carries
// (src/caps/alias.c): 2020-01-01 to 9999-12-31.
var (
	validFrom = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	validTo   = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
)

// measurementClaim encodes claim 273 as the firmware does (and as sdk/go's
// ApplicationEvidence reads it): [[258, bstr CoSWID {3: {17: {24: name,
// 7: [1, hash]}}}]].
func measurementClaim(name string, hash []byte) []byte {
	head := func(major byte, n int) []byte {
		if n < 24 {
			return []byte{major | byte(n)}
		}
		return []byte{major | 24, byte(n)}
	}
	var file []byte
	file = append(file, 0xA2, 0x18, 0x18) // map(2), key 24 (fs-name)
	file = append(file, head(0x60, len(name))...)
	file = append(file, name...)
	file = append(file, 0x07, 0x82, 0x01) // key 7 (hash), [1 (sha-256),
	file = append(file, head(0x40, len(hash))...)
	file = append(file, hash...)                              // hash-value]
	coswid := append([]byte{0xA1, 0x03, 0xA1, 0x11}, file...) // {3: {17: file}}
	claim := []byte{0x81, 0x82, 0x19, 0x01, 0x02}             // [[258,
	claim = append(claim, head(0x40, len(coswid))...)
	return append(claim, coswid...) // bstr]]
}

// ueidClaim is an RFC 9711 random UEID (type 0x01, 16 bytes) as a CBOR
// byte string.
func ueidClaim() []byte {
	return append([]byte{0x51, 0x01}, seq(0x80)[:16]...)
}

// claims is the claims set the partition states: the nonce, the UEID and
// the application measurement.
func claims(nonce []byte) *dice.ClaimsSet {
	return &dice.ClaimsSet{
		Nonce: nonce,
		Other: map[int64][]byte{
			dice.ClaimUeid: ueidClaim(),
			273:            measurementClaim("app", seq(0x27)),
		},
	}
}

func uccsExt(t *testing.T, c *dice.ClaimsSet) pkix.Extension {
	t.Helper()
	ext, err := dice.CreateUccsEvidenceExtension(c)
	if err != nil {
		t.Fatal(err)
	}
	return ext
}

// aliasCert is what the partition answers: the alias key certified by the
// signer (the DeviceID key), the nonce, UEID and measurement in the UCCS
// evidence, valid 2020 to 9999.
func aliasCert(t *testing.T, signer *ecdsa.PrivateKey, alias *ecdsa.PublicKey, nonce []byte) []byte {
	t.Helper()
	return certFrom(t, signer, alias, x509.ECDSAWithSHA256, validFrom, validTo,
		[]pkix.Extension{uccsExt(t, claims(nonce))})
}

// certFrom is an alias certificate signer signs over alias with the given
// signature algorithm, validity window and extensions, so a case can drop a
// claim, add a flag, move the window or pick a digest other than SHA-256.
func certFrom(t *testing.T, signer *ecdsa.PrivateKey, alias *ecdsa.PublicKey, alg x509.SignatureAlgorithm,
	notBefore, notAfter time.Time, exts []pkix.Extension) []byte {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:       big.NewInt(1),
		Subject:            pkix.Name{CommonName: "alias"},
		SignatureAlgorithm: alg,
		NotBefore:          notBefore,
		NotAfter:           notAfter,
		ExtraExtensions:    exts,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, alias, signer)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func rs(t *testing.T, k *ecdsa.PrivateKey, digest []byte) []byte {
	t.Helper()
	r, s, err := ecdsa.Sign(rand.Reader, k, digest)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return out
}

type fixture struct {
	dev, alias *ecdsa.PrivateKey
	in         Input
}

func newFixture(t *testing.T) *fixture {
	dev, alias := genKey(t), genKey(t)
	nonce, digest := seq(0x00), seq(0x20)
	return &fixture{dev: dev, alias: alias, in: Input{
		DeviceIDPub: pub64(t, &dev.PublicKey),
		AliasPub:    pub64(t, &alias.PublicKey),
		CertDER:     aliasCert(t, dev, &alias.PublicKey, nonce),
		Nonce:       nonce,
		Digest:      digest,
		Sig:         rs(t, alias, digest),
	}}
}

func TestCheckAcceptsTheDeviceEvidence(t *testing.T) {
	f := newFixture(t)
	if err := Check(f.in); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

// The partition's own answers (sdk/go/testdata/dice_service_vectors.txt,
// written by test/unit/test_dice_service.c) pass: its alias certificate is
// one go-xkms dice.Verify accepts, and alias_sig is over sha256(nonce).
func TestCheckAcceptsTheDiceServiceVectors(t *testing.T) {
	f, err := os.Open("../../sdk/go/testdata/dice_service_vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	v := map[string][]byte{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		name, val, ok := strings.Cut(sc.Text(), " ")
		if !ok || strings.HasPrefix(name, "#") {
			continue
		}
		b, err := hex.DecodeString(val)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		v[name] = b
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(v["alias_cert"])
	if err != nil {
		t.Fatal(err)
	}
	alias, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		t.Fatalf("alias key is %T", cert.PublicKey)
	}
	digest := sha256.Sum256(v["nonce"])
	in := Input{
		DeviceIDPub: v["deviceid_pub"],
		AliasPub:    pub64(t, alias),
		CertDER:     v["alias_cert"],
		Nonce:       v["nonce"],
		Digest:      digest[:],
		Sig:         v["alias_sig"],
	}
	if err := Check(in); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

func TestCheckRefuses(t *testing.T) {
	cases := []struct {
		name string
		edit func(t *testing.T, f *fixture)
		want string
	}{
		{"cert signed by another key", func(t *testing.T, f *fixture) {
			f.in.CertDER = aliasCert(t, genKey(t), &f.alias.PublicKey, f.in.Nonce)
		}, "certificate signature"},
		{"wrong nonce", func(t *testing.T, f *fixture) {
			f.in.CertDER = aliasCert(t, f.dev, &f.alias.PublicKey, seq(0x40))
		}, "nonce"},
		{"alias-pub mismatch", func(t *testing.T, f *fixture) {
			f.in.AliasPub = pub64(t, &genKey(t).PublicKey)
		}, "alias public key"},
		{"bad signature", func(t *testing.T, f *fixture) {
			f.in.Sig = rs(t, f.alias, seq(0x60))
		}, "alias signature"},
		{"signature by the DeviceID key", func(t *testing.T, f *fixture) {
			f.in.Sig = rs(t, f.dev, f.in.Digest)
		}, "alias signature"},
		{"truncated DER", func(t *testing.T, f *fixture) {
			f.in.CertDER = f.in.CertDER[:len(f.in.CertDER)-1]
		}, "certificate"},
		{"short DeviceID key", func(t *testing.T, f *fixture) {
			f.in.DeviceIDPub = f.in.DeviceIDPub[:63]
		}, "deviceid public key"},
		{"DeviceID key off the curve", func(t *testing.T, f *fixture) {
			f.in.DeviceIDPub = make([]byte, 64)
		}, "deviceid public key"},
		{"short signature", func(t *testing.T, f *fixture) {
			f.in.Sig = f.in.Sig[:63]
		}, "alias signature"},
		{"short nonce", func(t *testing.T, f *fixture) {
			f.in.Nonce = f.in.Nonce[:31]
		}, "nonce"},
		{"short alias key", func(t *testing.T, f *fixture) {
			f.in.AliasPub = f.in.AliasPub[:63]
		}, "alias public key"},
		{"alias key off the curve", func(t *testing.T, f *fixture) {
			f.in.AliasPub = make([]byte, 64)
		}, "alias public key"},
		{"short digest", func(t *testing.T, f *fixture) {
			f.in.Digest = f.in.Digest[:31]
		}, "digest"},
		{"cert signed with ECDSA-SHA384", func(t *testing.T, f *fixture) {
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA384, validFrom, validTo,
				[]pkix.Extension{uccsExt(t, claims(f.in.Nonce))})
		}, "certificate signature: algorithm"},
		{"cert with no UCCS evidence", func(t *testing.T, f *fixture) {
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA256, validFrom, validTo, nil)
		}, "UCCS-evidence"},
		{"expired cert", func(t *testing.T, f *fixture) {
			now := time.Now()
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA256,
				now.AddDate(-2, 0, 0), now.AddDate(-1, 0, 0), []pkix.Extension{uccsExt(t, claims(f.in.Nonce))})
		}, "validity"},
		{"cert not yet valid", func(t *testing.T, f *fixture) {
			now := time.Now()
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA256,
				now.AddDate(1, 0, 0), now.AddDate(2, 0, 0), []pkix.Extension{uccsExt(t, claims(f.in.Nonce))})
		}, "validity"},
		{"no UEID claim", func(t *testing.T, f *fixture) {
			c := claims(f.in.Nonce)
			delete(c.Other, dice.ClaimUeid)
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA256, validFrom, validTo,
				[]pkix.Extension{uccsExt(t, c)})
		}, "tfmdice: dice:"},
		{"no application measurement claim", func(t *testing.T, f *fixture) {
			c := claims(f.in.Nonce)
			delete(c.Other, 273)
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA256, validFrom, validTo,
				[]pkix.Extension{uccsExt(t, c)})
		}, "application measurement"},
		{"operational flag set", func(t *testing.T, f *fixture) {
			tcb, err := dice.CreateTcbInfoExtension(&dice.TcbInfo{Flags: &dice.OperationalFlags{Debug: true}})
			if err != nil {
				t.Fatal(err)
			}
			f.in.CertDER = certFrom(t, f.dev, &f.alias.PublicKey, x509.ECDSAWithSHA256, validFrom, validTo,
				[]pkix.Extension{tcb, uccsExt(t, claims(f.in.Nonce))})
		}, "tfmdice: dice:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.edit(t, f)
			err := Check(f.in)
			if err == nil {
				t.Fatal("Check accepted it")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not name %q", err, c.want)
			}
		})
	}
}
