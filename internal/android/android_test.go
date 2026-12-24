package android

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/JahazielCamposV/mp-proxy/internal/ca"
)

func TestTarget(t *testing.T) {
	for serial, want := range map[string][]string{"": {"-e"}, "emulator-5556": {"-s", "emulator-5556"}} {
		if got, err := target(serial); err != nil || !slices.Equal(got, want) {
			t.Errorf("target(%q) = %v, %v; want %v", serial, got, err, want)
		}
	}
	if _, err := target("R58M123ABC"); err == nil {
		t.Error("target accepted a physical device")
	}
}

func TestRestoreValue(t *testing.T) {
	const ours = "10.0.2.2:8888"
	for previous, want := range map[string]string{
		"": ":0", "null": ":0", ":0": ":0", ours: ":0",
		"proxy.example.com:8080": "proxy.example.com:8080",
	} {
		if got := restoreValue(previous, ours); got != want {
			t.Errorf("restoreValue(%q) = %q, want %q", previous, got, want)
		}
	}
}

// fakeAdb puts a fake adb in PATH and returns a function that reads the calls it got. FAKE_ROOT says whether
// `adb root` works.
func fakeAdb(t *testing.T, sdk, root string) func() string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake adb is a sh script")
	}
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> "$ADB_CALLS"
case "$*" in
  "-e shell settings get "*) echo proxy.example.com:8080 ;;
  "-e shell getprop "*) echo "$FAKE_SDK" ;;
  "-e shell id -u") if [ -f "$ADB_CALLS.root" ]; then echo 0; else echo 2000; fi ;;
  "-e root") if [ "$FAKE_ROOT" = yes ]; then touch "$ADB_CALLS.root"; fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ADB_CALLS", calls)
	t.Setenv("ANDROID_SERIAL", "")
	t.Setenv("FAKE_SDK", sdk)
	t.Setenv("FAKE_ROOT", root)
	return func() string {
		b, err := os.ReadFile(calls)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func testCA(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	crt := filepath.Join(dir, "ca.crt")
	if _, err := ca.Open(crt, filepath.Join(dir, "ca.key"), nil); err != nil {
		t.Fatal(err)
	}
	return crt
}

func connect(t *testing.T) *Emulator {
	t.Helper()
	e, err := Connect(8888)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestSubjectHash(t *testing.T) {
	b, err := os.ReadFile(testCA(t))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(b)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if got := subjectHash(cert); got != "98245d50" {
		t.Errorf("subjectHash = %s, want 98245d50", got)
	}
}

func TestConnectAndRestore(t *testing.T) {
	calls := fakeAdb(t, "33", "yes")
	if err := connect(t).Restore(); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"-e shell settings get global http_proxy",
		"-e shell settings put global http_proxy 10.0.2.2:8888",
		"-e shell " + removeScript,
		"-e shell settings put global http_proxy proxy.example.com:8080",
	}, "\n") + "\n"
	if got := calls(); got != want {
		t.Errorf("adb calls:\n%s\nwant:\n%s", got, want)
	}
}

func TestInstallCA(t *testing.T) {
	calls := fakeAdb(t, "34", "yes")
	crt := testCA(t)
	e := connect(t)
	for range 2 { // the second time adbd is already root
		if err := e.InstallCA(crt); err != nil {
			t.Fatal(err)
		}
	}
	got := calls()
	for call, n := range map[string]int{
		"-e root\n": 1,
		"-e push " + crt + " /data/local/tmp/98245d50.0\n": 2,
		"mount -t tmpfs tmpfs $D\n":                        2,
	} {
		if c := strings.Count(got, call); c != n {
			t.Errorf("%q called %d times, want %d\n%s", call, c, n, got)
		}
	}
	if err := e.Restore(); err != nil {
		t.Fatal(err)
	}
	before := calls()
	if err := e.InstallCA(crt); err != nil || calls() != before {
		t.Errorf("InstallCA after Restore must do nothing (err %v)", err)
	}
}

func TestInstallCARefused(t *testing.T) {
	calls := fakeAdb(t, "34", "no")
	err := connect(t).InstallCA(testCA(t))
	if err == nil || !strings.Contains(err.Error(), "Google APIs") {
		t.Errorf("Google Play image: err = %v", err)
	}
	if got := calls(); strings.Contains(got, " push ") || strings.Contains(got, "mount -t") {
		t.Errorf("the emulator was touched:\n%s", got)
	}
}

// Runs the on-device scripts in the host's sh, with the Android commands faked.
func TestScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	const fakes = `
mount() { echo "mount $*"; if [ "$1" = -t ]; then echo "tmpfs $4 tmpfs rw" >> "$MOUNTS"; fi; [ "$FAIL" != "$1 $2" ]; }
umount() { grep -q " $2 tmpfs " "$MOUNTS" || return 1; echo "umount $2"; grep -v " $2 tmpfs " "$MOUNTS" > "$MOUNTS.new"; mv "$MOUNTS.new" "$MOUNTS"; }
nsenter() { p=${1#--mount=/proc/}; p=${p%/ns/mnt}; shift 2; echo "ns $p: $1 $2"; [ $p != 12 ] && [ "$FAIL" != "$p $2" ]; }
pidof() { if [ $1 = zygote ]; then echo 10; else echo 20; fi; }
ps() { printf '  PID\n  %s\n  %s\n' $(($4+1)) $(($4+2)); }
chown() { :; }
chcon() { [ "$FAIL" != chcon ]; }
am() { :; }
`
	for name, tc := range map[string]struct {
		api     int
		fail    string
		noCT    bool // the CT directory doesn't exist
		userHad bool // the user store already has a mapproxy CA, installed by hand
	}{
		"before 14":           {33, "", false, false},
		"14+":                 {35, "", false, false},
		"16":                  {36, "", false, false},
		"17":                  {37, "", false, true},
		"17 without CT lists": {37, "", true, false},
		"chcon fails":         {33, "chcon", false, true},
		"zygote bind fails":   {35, "10 --bind", false, false},
		"CT remount fails":    {37, "-o remount,ro", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			apex14 := tc.api >= 34
			dir := t.TempDir()
			ct := filepath.Join(dir, "ct")
			store, apex, tmp, mounts := filepath.Join(dir, "store"), filepath.Join(dir, "apex"), filepath.Join(dir, "tmp"), filepath.Join(dir, "mounts")
			user, keep := filepath.Join(dir, "user"), filepath.Join(tmp, "mpca-user")
			files := map[string]string{filepath.Join(store, "system.0"): "s", filepath.Join(tmp, "ours.0"): "o", mounts: ""}
			if tc.userHad {
				files[filepath.Join(user, "ours.0")] = "u"
			}
			if apex14 {
				files[filepath.Join(apex, "apex.0")] = "a"
			}
			if !tc.noCT {
				if err := os.Mkdir(ct, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for f, body := range files {
				os.MkdirAll(filepath.Dir(f), 0o755)
				if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			local := strings.NewReplacer(storeDir, store, apexDir, apex, ctDir, ct, userDir, user, userKeep, keep, "/proc/mounts", mounts)
			sh := func(script string) (string, error) {
				cmd := exec.Command("sh", "-c", fakes+local.Replace(script))
				cmd.Env = append(os.Environ(), "MOUNTS="+mounts, "FAIL="+tc.fail)
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			mounted := func() bool { b, _ := os.ReadFile(mounts); return len(b) > 0 }
			// the user store holds want ("" = no file) and nothing of ours is kept aside
			userCA := func(when, want string) {
				t.Helper()
				b, err := os.ReadFile(filepath.Join(user, "ours.0"))
				if string(b) != want || (want == "") != (err != nil) {
					t.Errorf("%s: user CA = %q, want %q", when, b, want)
				}
				if _, err := os.Stat(keep); err == nil {
					t.Errorf("%s: %s left behind", when, keep)
				}
			}
			original := ""
			if tc.userHad {
				original = "u"
			}

			out, err := sh(scriptLib + fmt.Sprintf(installScript, tmp, "ours.0", tc.api))
			if (err != nil) != (tc.fail != "") || mounted() != (tc.fail == "") {
				t.Fatalf("err = %v, mounted = %v\n%s", err, mounted(), out)
			}
			if _, err := os.Stat(filepath.Join(tmp, "mpca")); err == nil {
				t.Error("temporary files left behind")
			}
			if tc.fail != "" {
				userCA("failed install", original)
			} else if b, _ := os.ReadFile(filepath.Join(user, "ours.0")); string(b) != "o" {
				t.Errorf("user CA after install = %q", b)
			}
			if tc.fail == "" {
				hidden := strings.Contains(out, "mount -t tmpfs tmpfs "+ct+"\n") && strings.Contains(out, "mount -o remount,ro "+ct+"\n")
				if hidden != (tc.api >= 36 && !tc.noCT) || (!hidden && strings.Contains(out, ct)) {
					t.Errorf("API %d: CT list hidden = %v\n%s", tc.api, hidden, out)
				}
			}
			for _, ns := range []string{"10", "20", "11", "21"} {
				bind := "ns " + ns + ": /system/bin/mount --bind\n"
				if tc.fail == "" && strings.Contains(out, bind) != apex14 {
					t.Errorf("bind in namespace %s = %v\n%s", ns, !apex14, out)
				}
				if apex14 && !strings.Contains(out, "ns "+ns+": /system/bin/sh -c\n") {
					t.Errorf("no cleanup in namespace %s\n%s", ns, out)
				}
			}
			if !apex14 && strings.Contains(out, "ns ") {
				t.Errorf("nsenter used without an APEX store\n%s", out)
			}
			if _, err := os.Stat(ct); tc.noCT && err == nil {
				t.Error("the CT directory must not be created")
			}
			if tc.fail != "" {
				return
			}
			want := "system.0"
			if apex14 {
				want = "apex.0"
			}
			if _, err := os.Stat(filepath.Join(tmp, "..", "store", want)); err != nil {
				t.Error(err)
			}
			os.WriteFile(filepath.Join(tmp, "ours.0"), []byte("o"), 0o644) // pushed again
			if out, err := sh(scriptLib + fmt.Sprintf(installScript, tmp, "ours.0", tc.api)); err != nil {
				t.Fatalf("reinstall: %v\n%s", err, out)
			}
			if out, err := sh(removeScript); err != nil || mounted() {
				t.Errorf("remove: err = %v, mounted = %v\n%s", err, mounted(), out)
			}
			userCA("after remove", original)
		})
	}
}
