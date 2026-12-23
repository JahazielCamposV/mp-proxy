package ca

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestConstraints(t *testing.T) {
	cases := []struct {
		name   string
		all    bool
		filter []string
		want   []string
	}{
		{"all sites has no limit", true, []string{"a.com"}, nil},
		{"list is sorted, deduped and stripped of wildcards", false, []string{"*.b.com", "a.com", "b.com", " A.com "}, []string{"a.com", "b.com"}},
		{"empty list signs nothing real", false, nil, []string{"invalid"}},
	}
	for _, tc := range cases {
		if got := Constraints(tc.all, tc.filter); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func caPaths(t *testing.T) (string, string) {
	dir := t.TempDir()
	return filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
}

func readCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(b)
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOpenCACreatesAndReuses(t *testing.T) {
	certFile, keyFile := caPaths(t)
	ca, err := Open(certFile, keyFile, []string{"example.com"})
	if err != nil {
		t.Fatal(err)
	}
	first := ca.cert
	if !reflect.DeepEqual(first.PermittedDNSDomains, []string{"example.com"}) || !first.IsCA {
		t.Fatalf("unexpected CA cert %+v", first.PermittedDNSDomains)
	}
	again, err := Open(certFile, keyFile, []string{"example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !again.cert.Equal(first) {
		t.Error("same constraints and a valid cert must reuse the certificate")
	}
}

func TestReissueKeepsSPKI(t *testing.T) {
	certFile, keyFile := caPaths(t)
	ca, err := Open(certFile, keyFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := ca.cert.RawSubjectPublicKeyInfo
	if _, err := ca.CertFor("a.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := ca.reissue([]string{"example.com"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ca.cert.RawSubjectPublicKeyInfo, before) {
		t.Error("reissue must keep the key, so the SPKI hash Chrome trusts does not change")
	}
	if len(ca.cache) != 0 {
		t.Error("reissue must drop the cached site certificates")
	}
	if !reflect.DeepEqual(readCert(t, certFile).PermittedDNSDomains, []string{"example.com"}) {
		t.Error("the file on disk must hold the new certificate")
	}
	re, err := Open(certFile, keyFile, []string{"other.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(re.cert.RawSubjectPublicKeyInfo, before) || !reflect.DeepEqual(re.cert.PermittedDNSDomains, []string{"other.com"}) {
		t.Errorf("reopen with new constraints: %v", re.cert.PermittedDNSDomains)
	}
}

func TestCertForRespectsNameConstraints(t *testing.T) {
	certFile, keyFile := caPaths(t)
	ca, err := Open(certFile, keyFile, []string{"example.com"})
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	verify := func(host string) error {
		tc, err := ca.CertFor(host)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(tc.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots})
		return err
	}
	if err := verify("www.example.com"); err != nil {
		t.Errorf("in-scope host must verify: %v", err)
	}
	if err := verify("evil.com"); err == nil {
		t.Error("a host outside the constraints must not verify")
	}
	a, _ := ca.CertFor("www.example.com")
	b, _ := ca.CertFor("www.example.com")
	if a != b {
		t.Error("site certificates are cached")
	}
}

func writeCert(t *testing.T, path string, key *ecdsa.PrivateKey, notBefore, notAfter time.Time) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "old"},
		NotBefore: notBefore, NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		t.Fatal(err)
	}
}

func writeKey(t *testing.T, path string) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalECPrivateKey(key)
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestOpenCAReissuesExpiredOrExpiringCert(t *testing.T) {
	cases := []struct {
		name      string
		notBefore time.Time
		notAfter  time.Time
	}{
		{"expired", time.Now().AddDate(-6, 0, 0), time.Now().AddDate(-1, 0, 0)},
		{"expires within 30 days", time.Now().AddDate(-1, 0, 0), time.Now().AddDate(0, 0, 10)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			certFile, keyFile := caPaths(t)
			key := writeKey(t, keyFile)
			writeCert(t, certFile, key, tc.notBefore, tc.notAfter)
			ca, err := Open(certFile, keyFile, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !ca.cert.NotAfter.After(time.Now().AddDate(1, 0, 0)) {
				t.Errorf("certificate not renewed: NotAfter=%v", ca.cert.NotAfter)
			}
			if !ca.cert.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey) {
				t.Error("renewal must keep the key")
			}
		})
	}
}

func TestOpenCAWithNonECDSACertReissues(t *testing.T) {
	certFile, keyFile := caPaths(t)
	key := writeKey(t, keyFile)
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "rsa"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rk.PublicKey, rk)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644)
	ca, err := Open(certFile, keyFile, nil) // must not panic
	if err != nil {
		t.Fatal(err)
	}
	if !ca.cert.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey) {
		t.Error("the reissued cert must use the existing key")
	}
}

func TestOpenCAKeyReadErrorDoesNotOverwrite(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read any file")
	}
	certFile, keyFile := caPaths(t)
	writeKey(t, keyFile)
	original, _ := os.ReadFile(keyFile)
	if err := os.Chmod(keyFile, 0200); err != nil { // writable but not readable: overwriting would succeed
		t.Fatal(err)
	}
	_, err := Open(certFile, keyFile, nil)
	if err == nil {
		t.Fatal("expected the read error")
	}
	os.Chmod(keyFile, 0600)
	if now, _ := os.ReadFile(keyFile); string(now) != string(original) {
		t.Fatal("the existing key was overwritten")
	}
	if _, err := os.Stat(certFile); err == nil {
		t.Fatal("no certificate must be written")
	}
}

func TestOpenCAKeyNotPEM(t *testing.T) {
	certFile, keyFile := caPaths(t)
	os.WriteFile(keyFile, []byte("garbage"), 0600)
	if _, err := Open(certFile, keyFile, nil); err == nil {
		t.Fatal("expected an error")
	}
	if b, _ := os.ReadFile(keyFile); string(b) != "garbage" {
		t.Fatal("an unreadable key must not be overwritten")
	}
}

func TestRestrictReissuesOnlyWhenConstraintsChange(t *testing.T) {
	certFile, keyFile := caPaths(t)
	ca, err := Open(certFile, keyFile, []string{"a.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ca.CertFor("www.a.com"); err != nil {
		t.Fatal(err)
	}
	before := ca.Cert()
	if err := ca.Restrict([]string{"a.com"}); err != nil {
		t.Fatal(err)
	}
	if ca.Cert() != before || len(ca.cache) != 1 {
		t.Error("same constraints: the certificate and the cache must stay")
	}
	if err := ca.Restrict([]string{"b.com"}); err != nil {
		t.Fatal(err)
	}
	if ca.Cert() == before || !reflect.DeepEqual(ca.Cert().PermittedDNSDomains, []string{"b.com"}) || len(ca.cache) != 0 {
		t.Error("different constraints must reissue and drop the cache")
	}
}

func TestOnReissue(t *testing.T) {
	certFile, keyFile := caPaths(t)
	ca, err := Open(certFile, keyFile, []string{"a.com"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	ca.OnReissue(func() { got = ca.Cert().PermittedDNSDomains }) // Cert locks: the callback must run unlocked
	if err := ca.Restrict([]string{"a.com"}); err != nil || got != nil {
		t.Fatalf("no reissue, no callback: %v %v", got, err)
	}
	if err := ca.Restrict([]string{"b.com"}); err != nil || !reflect.DeepEqual(got, []string{"b.com"}) {
		t.Errorf("callback after reissue: %v %v", got, err)
	}
}
