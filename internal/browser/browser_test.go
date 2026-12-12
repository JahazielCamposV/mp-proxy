package browser

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"testing"
	"time"
)

func TestSPKIHashIsStableAcrossCertificatesOfTheSameKey(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(serial int64) *x509.Certificate {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "t"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := x509.ParseCertificate(der)
		return c
	}
	a, b := issue(1), issue(2)
	if SPKIHash(a) != SPKIHash(b) {
		t.Error("the hash depends on the key, not on the certificate")
	}
	sum := sha256.Sum256(a.RawSubjectPublicKeyInfo)
	if SPKIHash(a) != base64.StdEncoding.EncodeToString(sum[:]) {
		t.Error("the hash must be base64(sha256(SPKI))")
	}
}
