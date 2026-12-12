package browser

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

// SPKIHash is the hash Chrome takes in --ignore-certificate-errors-spki-list to trust a certificate's key.
func SPKIHash(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func chromePath() string {
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		}
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			candidates = append(candidates, filepath.Join(os.Getenv(env), "Google", "Chrome", "Application", "chrome.exe"))
		}
	default:
		for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
			if p, err := exec.LookPath(n); err == nil {
				candidates = append(candidates, p)
			}
		}
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// Launch opens an isolated Chrome (its own profile) that uses the proxy on the given port and trusts only
// the key of caCert, with one tab per url. It never touches the system trust store or the normal Chrome.
func Launch(port int, caCert *x509.Certificate, urls ...string) {
	bin := chromePath()
	if bin == "" {
		log.Printf("no encontré Chrome; ábrelo a mano con --proxy-server=127.0.0.1:%d --ignore-certificate-errors-spki-list=%s", port, SPKIHash(caCert))
		return
	}
	profile := filepath.Join(os.TempDir(), "mapproxy-chrome")
	args := []string{
		"--user-data-dir=" + profile,
		"--proxy-server=127.0.0.1:" + strconv.Itoa(port),
		"--ignore-certificate-errors-spki-list=" + SPKIHash(caCert),
		"--no-first-run",
		"--disable-background-networking", // less noise from Chrome internal services in the inspector
		"--disable-component-update",
		"--disable-sync",
		"--no-default-browser-check",
	}
	for _, u := range urls {
		if u != "" {
			args = append(args, u)
		}
	}
	cmd := exec.Command(bin, args...)
	if err := cmd.Start(); err != nil {
		log.Printf("no pude abrir Chrome: %v", err)
		return
	}
	log.Printf("Chrome aislado abierto (perfil: %s)", profile)
}
