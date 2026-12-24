// Package android points a running Android emulator at mapproxy: system proxy and a temporary CA.
package android

import (
	"context"
	"crypto/md5"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// hostAlias is how an emulator reaches the loopback of the machine running it.
const hostAlias = "10.0.2.2"

const (
	storeDir = "/system/etc/security/cacerts"
	apexDir  = "/apex/com.android.conscrypt/cacerts"
	tmpDir   = "/data/local/tmp"
	ctDir    = "/data/misc/keychain/ct" // Certificate Transparency log list
	userDir  = "/data/misc/user/0/cacerts-added"
	userKeep = tmpDir + "/mpca-user" // while it exists the user CA is ours; holds the user's own copy, if any
)

// The CA goes into a tmpfs over the system store (a reboot discards it). Android 14+ reads the CAs from the
// conscrypt APEX instead, and /apex is private per mount namespace, so there the store is also bind mounted over
// the APEX one here, in each zygote (new apps inherit it) and in each running app. From Android 16 apps may
// require Certificate Transparency, which our CA can't satisfy: an empty tmpfs hides the log list, and without
// it CT isn't enforced. Chrome (and Custom Tabs) only adds user CAs to its own root store, so the CA also goes
// into the user store, which is on disk: unmount takes it out and puts back a copy the user had. Android's sh
// is mksh.
const scriptLib = `set -e
D=` + storeDir + `
A=` + apexDir + `
C=` + ctDir + `
UD=` + userDir + `
M=` + userKeep + `
Z="$(pidof zygote || true) $(pidof zygote64 || true)"
# mounts can be stacked, so each one is undone repeatedly
U="for i in 1 2 3 4 5; do umount -l $A 2>/dev/null || break; done
for i in 1 2 3 4 5; do grep -q ' $D tmpfs ' /proc/mounts && umount -l $D || break; done"
trust_changed() { am broadcast -a android.security.action.TRUST_STORE_CHANGED >/dev/null 2>&1 || true; }
in_ns() { p=$1; shift; nsenter --mount=/proc/$p/ns/mnt -- "$@"; }
# every app of every zygote, in parallel; one may die meanwhile
in_apps() {
  for z in $Z; do
    for p in $(ps -o PID -P $z | grep -v PID); do in_ns $p "$@" 2>/dev/null || true & done
  done
  wait
}
unmount() {
  eval "$U"
  for i in 1 2 3 4 5; do grep -q " $C tmpfs " /proc/mounts && umount -l $C || break; done
  if [ -d $A ]; then
    for z in $Z; do in_ns $z /system/bin/sh -c "$U" || true; done
    in_apps /system/bin/sh -c "$U"
  fi
  if [ -d $M ]; then
    o=$(cat $M/ours 2>/dev/null || true)
    [ -z "$o" ] || rm -f $UD/$o
    for f in $M/*.0; do # moving it relabels it, and the system won't read it with the label of tmp
      [ ! -e "$f" ] || { mv "$f" $UD/; chcon u:object_r:misc_user_data_file:s0 $UD/${f##*/}; }
    done
    rm -rf $M
    trust_changed
  fi
  for m in $D $C; do
    if grep -q " $m tmpfs " /proc/mounts; then echo "no pude desmontar $m" >&2; return 1; fi
  done
}
`

// installScript follows scriptLib. It unmounts first, so it can run again, and undoes everything if it fails
// after mounting, so the store is never left empty or partial.
const installScript = `T=%[1]s/mpca
F=%[1]s/%[2]s
trap 'rm -rf $T $F' EXIT
trap 'exit 1' HUP INT TERM
unmount
if [ -d $A ]; then S=$A; else S=$D; fi
rm -rf $T
mkdir -p $T
cp $S/* $T/
mount -t tmpfs tmpfs $D
trap 'unmount || true; rm -rf $T $F' EXIT
cp $T/* $D/
cp $F $D/
chown root:root $D $D/*
chmod 755 $D
chmod 644 $D/*
chcon u:object_r:system_file:s0 $D $D/*
if [ -d $A ]; then
  mount --bind $D $A
  [ "$Z" != " " ] || { echo "no encontré el proceso zygote" >&2; exit 1; }
  for z in $Z; do in_ns $z /system/bin/mount --bind $D $A; done
  in_apps /system/bin/mount --bind $D $A
fi
mkdir $M
chmod 700 $M
echo %[2]s > $M/ours
[ ! -e $UD/%[2]s ] || mv $UD/%[2]s $M/
if [ ! -d $UD ]; then
  mkdir -p $UD
  chown system:system $UD
  chmod 755 $UD
  chcon u:object_r:misc_user_data_file:s0 $UD
fi
cp $F $UD/
chown system:system $UD/%[2]s
chmod 644 $UD/%[2]s
chcon u:object_r:misc_user_data_file:s0 $UD/%[2]s
trust_changed
if [ %[3]d -ge 36 ] && [ -d $C ]; then # no directory, no list; the system creates it with its own owner
  mount -t tmpfs tmpfs $C
  chown root:root $C
  chmod 755 $C
  chcon u:object_r:keychain_data_file:s0 $C
  mount -o remount,ro $C
fi
trap 'rm -rf $T $F' EXIT`

const removeScript = scriptLib + "unmount"

func adbPath() (string, error) {
	if p, err := exec.LookPath("adb"); err == nil {
		return p, nil
	}
	name := "adb"
	if runtime.GOOS == "windows" {
		name = "adb.exe"
	}
	home, _ := os.UserHomeDir()
	for _, sdk := range [][]string{
		{os.Getenv("ANDROID_HOME")},
		{os.Getenv("ANDROID_SDK_ROOT")},
		{home, "Library", "Android", "sdk"},
		{home, "Android", "Sdk"},
		{os.Getenv("LOCALAPPDATA"), "Android", "Sdk"},
	} {
		if sdk[0] == "" { // unset variable: don't probe a relative path
			continue
		}
		p := filepath.Join(append(sdk, "platform-tools", name)...)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no encontré adb; instala las platform-tools del SDK de Android o define ANDROID_HOME")
}

// target returns the adb arguments that select the emulator, given ANDROID_SERIAL.
func target(serial string) ([]string, error) {
	if serial == "" {
		return []string{"-e"}, nil
	}
	if !strings.HasPrefix(serial, "emulator-") {
		return nil, fmt.Errorf("ANDROID_SERIAL=%s no es un emulador y %s solo existe en emuladores", serial, hostAlias)
	}
	return []string{"-s", serial}, nil
}

// restoreValue is what http_proxy goes back to. ":0" means no proxy; ours left behind by a run that died
// counts as none.
func restoreValue(previous, ours string) string {
	switch previous {
	case "", "null", ":0", ours:
		return ":0"
	}
	return previous
}

func run(adb string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // the CA script visits every app
	defer cancel()
	cmd := exec.CommandContext(ctx, adb, args...)
	cmd.WaitDelay = time.Second // a child of adb (its server) may keep the pipes open
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		name, _, _ := strings.Cut(strings.Join(args, " "), "\n") // don't repeat a whole script
		return "", fmt.Errorf("adb %s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// subjectHash is `openssl x509 -subject_hash_old`: the file name Android looks a CA up by.
func subjectHash(cert *x509.Certificate) string {
	sum := md5.Sum(cert.RawSubject)
	return fmt.Sprintf("%08x", binary.LittleEndian.Uint32(sum[:4]))
}

// Emulator is a connected emulator. The mutex keeps a CA install and Restore from overlapping.
type Emulator struct {
	adb      string
	dev      []string
	previous string
	ours     string
	mu       sync.Mutex
	restored bool
}

func (e *Emulator) run(args ...string) (string, error) {
	return run(e.adb, append(append([]string(nil), e.dev...), args...)...)
}

func (e *Emulator) putProxy(v string) error {
	_, err := e.run("shell", "settings", "put", "global", "http_proxy", v)
	return err
}

// Connect sets the emulator's system proxy to mapproxy on the given host port.
func Connect(port int) (*Emulator, error) {
	dev, err := target(os.Getenv("ANDROID_SERIAL"))
	if err != nil {
		return nil, err
	}
	adb, err := adbPath()
	if err != nil {
		return nil, err
	}
	e := &Emulator{adb: adb, dev: dev, ours: hostAlias + ":" + strconv.Itoa(port)}
	e.previous, err = e.run("shell", "settings", "get", "global", "http_proxy")
	if err != nil {
		return nil, fmt.Errorf("%w (¿hay un único emulador encendido? si hay varios, define ANDROID_SERIAL=emulator-5554)", err)
	}
	if err := e.putProxy(e.ours); err != nil {
		_ = e.putProxy(restoreValue(e.previous, e.ours)) // a timed out put may still have been applied
		return nil, err
	}
	return e, nil
}

// root restarts adbd as root if it isn't already.
func (e *Emulator) root() error {
	if uid, err := e.run("shell", "id", "-u"); err != nil || uid == "0" {
		return err
	}
	// `adb root` can exit 0 and still fail, so only `id -u` tells.
	_, rootErr := e.run("root")
	_, _ = e.run("wait-for-device")
	for i := 0; i < 15; i++ {
		if uid, err := e.run("shell", "id", "-u"); err == nil && uid == "0" {
			return nil
		}
		time.Sleep(200 * time.Millisecond) // adbd may still be reconnecting
	}
	err := errors.New(`la imagen no permite root (Google Play); usa un emulador con imagen "Google APIs"`)
	return errors.Join(err, rootErr)
}

// InstallCA makes every app of the emulator trust certFile until Restore or a reboot. Calling it again
// replaces the certificate; after Restore it does nothing.
func (e *Emulator) InstallCA(certFile string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.restored {
		return nil
	}
	b, err := os.ReadFile(certFile)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return fmt.Errorf("%s no es un certificado PEM", certFile)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return fmt.Errorf("%s: %w", certFile, err)
	}
	out, err := e.run("shell", "getprop", "ro.build.version.sdk")
	if err != nil {
		return err
	}
	sdk, err := strconv.Atoi(out)
	if err != nil {
		return fmt.Errorf("no pude leer la versión de Android (%q)", out)
	}
	if err := e.root(); err != nil {
		return err
	}
	name := subjectHash(cert) + ".0"
	if _, err := e.run("push", certFile, tmpDir+"/"+name); err != nil {
		return err
	}
	if _, err := e.run("shell", scriptLib+fmt.Sprintf(installScript, tmpDir, name, sdk)); err != nil {
		return err
	}
	if sdk >= 36 {
		log.Printf("mientras dure, el emulador no verifica Certificate Transparency; si la app ya estaba abierta, reiníciala (las que ya cargaron la lista la conservan)")
	}
	return nil
}

// Restore removes the CA and puts the previous proxy back; it tries both even if one fails.
func (e *Emulator) Restore() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.restored = true
	_, caErr := e.run("shell", removeScript)
	return errors.Join(caErr, e.putProxy(restoreValue(e.previous, e.ours)))
}
