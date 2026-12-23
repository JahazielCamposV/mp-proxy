package ca

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// CA is the local certificate authority that signs the per-host certificates of intercepted sites.
type CA struct {
	certFile, keyFile string
	cert              *x509.Certificate
	key               *ecdsa.PrivateKey
	mu                sync.Mutex
	cache             map[string]*tls.Certificate
	onReissue         func()
}

// OnReissue sets the function called every time the certificate is reissued from now on.
func (ca *CA) OnReissue(fn func()) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	ca.onReissue = fn
}

// permittedDomains turns the filter into Name Constraints: the CA will only be able to sign for those domains.
func permittedDomains(filter []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range filter {
		d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f)), "*.")
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

func sameDomains(a, b []string) bool {
	a = append([]string(nil), a...)
	sort.Strings(a)
	return strings.Join(a, ",") == strings.Join(b, ",")
}

const caRenewBefore = 30 * 24 * time.Hour

func reusable(cert *x509.Certificate, key *ecdsa.PrivateKey, permitted []string, now time.Time) bool {
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	return ok && pub.Equal(&key.PublicKey) &&
		sameDomains(cert.PermittedDNSDomains, permitted) &&
		now.After(cert.NotBefore) && now.Add(caRenewBefore).Before(cert.NotAfter)
}

// Open reuses the key if it exists: that way the hash (SPKI) the isolated Chrome uses
// does not change even if the certificate is reissued after a filter change or because it expired.
func Open(certFile, keyFile string, permitted []string) (*CA, error) {
	ca := &CA{certFile: certFile, keyFile: keyFile, cache: map[string]*tls.Certificate{}}
	kb, err := os.ReadFile(keyFile)
	switch {
	case err == nil:
		kp, _ := pem.Decode(kb)
		if kp == nil {
			return nil, fmt.Errorf("%s no es una llave PEM", keyFile)
		}
		key, err := x509.ParseECPrivateKey(kp.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", keyFile, err)
		}
		ca.key = key
		if cb, err := os.ReadFile(certFile); err == nil {
			if cp, _ := pem.Decode(cb); cp != nil {
				if cert, err := x509.ParseCertificate(cp.Bytes); err == nil && reusable(cert, key, permitted, time.Now()) {
					ca.cert = cert
					return ca, nil
				}
			}
		}
	case os.IsNotExist(err):
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		kder, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0600); err != nil {
			return nil, err
		}
		ca.key = key
		log.Printf("llave de la CA generada: %s (no la compartas)", keyFile)
	default:
		return nil, fmt.Errorf("no pude leer %s: %w", keyFile, err)
	}
	if err := ca.reissue(permitted); err != nil {
		return nil, err
	}
	return ca, nil
}

// Constraints: with "all sites" the CA has no limit (so who trusts it matters);
// with a list, only those domains; with an empty list, "invalid" (it signs nothing real).
func Constraints(all bool, filter []string) []string {
	if all {
		return nil
	}
	if d := permittedDomains(filter); len(d) > 0 {
		return d
	}
	return []string{"invalid"}
}

// Restrict reissues the certificate (same key) only when the permitted domains differ from the current ones;
// reissuing drops the cache of site certificates.
func (ca *CA) Restrict(permitted []string) error {
	ca.mu.Lock()
	same := sameDomains(ca.cert.PermittedDNSDomains, permitted)
	ca.mu.Unlock()
	if same {
		return nil
	}
	return ca.reissue(permitted)
}

// Cert returns the current CA certificate.
func (ca *CA) Cert() *x509.Certificate {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return ca.cert
}

func (ca *CA) reissue(permitted []string) error {
	serial, err := randSerial()
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "mapproxy local CA", Organization: []string{"mapproxy"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(5, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
	}
	if len(permitted) > 0 {
		tmpl.PermittedDNSDomains = permitted
		tmpl.PermittedDNSDomainsCritical = true
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &ca.key.PublicKey, ca.key)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	if err := os.WriteFile(ca.certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		return err
	}
	ca.mu.Lock()
	ca.cert = cert
	ca.cache = map[string]*tls.Certificate{}
	onReissue := ca.onReissue
	ca.mu.Unlock()
	if len(permitted) == 0 {
		log.Printf("CA lista: %s (todos los sitios: puede firmar cualquier dominio)", ca.certFile)
	} else {
		log.Printf("CA lista: %s (limitada a: %v)", ca.certFile, permitted)
	}
	if onReissue != nil {
		onReissue() // outside the lock: it may call back into the CA
	}
	return nil
}

func randSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
}

func (ca *CA) CertFor(host string) (*tls.Certificate, error) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	if c, ok := ca.cache[host]; ok {
		return c, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := randSerial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return nil, err
	}
	c := &tls.Certificate{Certificate: [][]byte{der, ca.cert.Raw}, PrivateKey: key}
	ca.cache[host] = c
	return c, nil
}
