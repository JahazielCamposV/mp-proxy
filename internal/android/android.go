// Package android points a running Android emulator at the proxy through adb, and undoes it.
package android

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Runner runs adb with the given arguments and returns its standard output.
type Runner func(args ...string) (string, error)

// HostAlias is how the emulator reaches the loopback of the machine that runs it.
const HostAlias = "10.0.2.2"

const downloadDir = "/sdcard/Download"

// Shared storage is mounted a few seconds after the emulator reports it has booted; until then a push
// to downloadDir fails.
const (
	pushAttempts = 10
	pushRetry    = 2 * time.Second
)

var sleep = time.Sleep // replaced by the tests

var removeProxyArgs = []string{"shell", "settings", "put", "global", "http_proxy", ":0"}

// Emulator is the emulator Setup connected. Its commands name it by serial, so a device connected or
// disconnected later cannot make them fail or reach another one.
type Emulator struct {
	serial string
	run    Runner // already bound to serial
}

// NewRunner runs the adb binary at adbPath, without a shell. adb's standard error goes into the error.
func NewRunner(adbPath string) Runner {
	return func(args ...string) (string, error) {
		out, err := exec.Command(adbPath, args...).Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return string(out), err
	}
}

// Find locates adb: on the PATH, then in the SDK the environment names, then in the default SDK of the OS.
func Find() (string, error) {
	return find(runtime.GOOS, os.Getenv, exec.LookPath, func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && !info.IsDir()
	})
}

func find(goos string, getenv func(string) string, lookPath func(string) (string, error), isFile func(string) bool) (string, error) {
	if p, err := lookPath("adb"); err == nil {
		return p, nil
	}
	name := "adb"
	if goos == "windows" {
		name = "adb.exe"
	}
	for _, sdk := range []string{getenv("ANDROID_HOME"), getenv("ANDROID_SDK_ROOT"), defaultSDK(goos, getenv)} {
		if sdk == "" {
			continue
		}
		if p := filepath.Join(sdk, "platform-tools", name); isFile(p) {
			return p, nil
		}
	}
	return "", errors.New("no encontré adb: instala las Platform-Tools del SDK de Android, agrégalas al PATH o define ANDROID_HOME con la carpeta del SDK")
}

func defaultSDK(goos string, getenv func(string) string) string {
	base, rest := "HOME", []string{"Android", "Sdk"}
	switch goos {
	case "darwin":
		rest = []string{"Library", "Android", "sdk"}
	case "windows":
		base = "LOCALAPPDATA"
	}
	dir := getenv(base)
	if dir == "" {
		return ""
	}
	return filepath.Join(append([]string{dir}, rest...)...)
}

// Setup leaves the CA certificate in the emulator's Downloads folder and then sends its traffic to the
// proxy on the given port of this machine. If either fails, the emulator is left without a proxy.
func Setup(run Runner, port int, caFile string) (*Emulator, error) {
	e, err := connect(run)
	if err != nil {
		return nil, err
	}
	if err := checkEmulator(e.run); err != nil {
		return nil, err
	}
	if err := e.setUp(port, caFile); err != nil {
		// Restore also clears a proxy left by an earlier run that died, which would leave it offline.
		return nil, errors.Join(err, e.Restore())
	}
	// Only a shortcut for the user: the steps in NextSteps work without it.
	if _, err := e.run("shell", "am", "start", "-a", "android.settings.SECURITY_SETTINGS"); err != nil {
		log.Printf("no pude abrir los ajustes de seguridad en el emulador, ábrelos a mano: %v", err)
	}
	return e, nil
}

// connect picks the device to work with. It is the only place that sends commands without a serial.
func connect(run Runner) (*Emulator, error) {
	if err := checkDevice(run); err != nil {
		return nil, err
	}
	out, err := run("get-serialno")
	serial := strings.TrimSpace(out)
	if err == nil && (serial == "" || serial == "unknown") {
		err = fmt.Errorf("adb respondió %q", serial)
	}
	if err != nil {
		return nil, fmt.Errorf("no pude leer el número de serie del emulador: %w", err)
	}
	bound := func(args ...string) (string, error) {
		return run(append([]string{"-s", serial}, args...)...)
	}
	return &Emulator{serial: serial, run: bound}, nil
}

func (e *Emulator) setUp(port int, caFile string) error {
	// Before the proxy, so the emulator keeps its network while we wait for its storage.
	if err := pushCA(e.run, caFile); err != nil {
		return fmt.Errorf("no pude copiar la CA al emulador: %w", err)
	}
	// The setting may be applied even if this fails: a Ctrl+C also reaches adb and can kill it afterwards.
	if _, err := e.run("shell", "settings", "put", "global", "http_proxy", HostAlias+":"+strconv.Itoa(port)); err != nil {
		return fmt.Errorf("no pude configurar el proxy en el emulador: %w", err)
	}
	return nil
}

// pushCA copies the certificate to Downloads, retrying while the emulator's storage is not ready.
func pushCA(run Runner, caFile string) error {
	var err error
	for attempt := 1; attempt <= pushAttempts; attempt++ {
		if _, err = run("push", caFile, path.Join(downloadDir, filepath.Base(caFile))); err == nil || attempt == pushAttempts {
			break
		}
		if attempt == 1 {
			log.Print("esperando el almacenamiento del emulador para copiar la CA (tarda unos segundos después de arrancar)")
		}
		sleep(pushRetry)
	}
	return err
}

// checkDevice requires exactly one usable device (adb picks the one in ANDROID_SERIAL when it is set).
func checkDevice(run Runner) error {
	state, err := run("get-state")
	if err != nil && strings.Contains(err.Error(), "more than one") {
		return fmt.Errorf("hay más de un dispositivo Android conectado: define ANDROID_SERIAL con el que quieras usar (\"adb devices\" los lista), por ejemplo ANDROID_SERIAL=emulator-5554 (%w)", err)
	}
	if state = strings.TrimSpace(state); err == nil && state == "device" {
		return nil
	}
	if err == nil {
		err = fmt.Errorf("estado: %s", state)
	}
	return fmt.Errorf("no hay ningún dispositivo Android listo: abre el emulador, espera a que termine de arrancar y vuelve a ejecutar mapproxy (%w)", err)
}

// checkEmulator refuses a physical device: there HostAlias is not this machine, and the proxy would
// leave it without network.
func checkEmulator(run Runner) error {
	for _, prop := range []string{"ro.kernel.qemu", "ro.boot.qemu"} {
		out, err := run("shell", "getprop", prop)
		if err != nil {
			return fmt.Errorf("no pude comprobar que el dispositivo sea un emulador: %w", err)
		}
		if strings.TrimSpace(out) == "1" {
			return nil
		}
	}
	return errors.New("-android solo funciona con el emulador de Android: en un dispositivo físico " + HostAlias + " no es esta máquina y se quedaría sin red (si además hay un emulador abierto, elígelo con ANDROID_SERIAL)")
}

// Restore removes the proxy from the emulator. Running it again leaves the emulator the same.
func (e *Emulator) Restore() error {
	if _, err := e.run(removeProxyArgs...); err != nil {
		return fmt.Errorf("no pude quitar el proxy del emulador, quítalo a mano con \"%s\": %w", e.removeProxyCommand(), err)
	}
	return nil
}

// removeProxyCommand is what the user types to remove the proxy from the emulator by hand.
func (e *Emulator) removeProxyCommand() string {
	return "adb -s " + e.serial + " " + strings.Join(removeProxyArgs, " ")
}

// NextSteps is what the user still has to do by hand after Setup. listMode is true when only the listed
// sites are intercepted: changing that list reissues the CA.
func (e *Emulator) NextSteps(caFile string, listMode bool) []string {
	steps := []string{
		fmt.Sprintf("falta instalar la CA en el emulador: Ajustes → Seguridad (o Seguridad y privacidad → Más seguridad y privacidad) → Cifrado y credenciales → Instalar un certificado → Certificado de CA, y elige %s en Descargas", filepath.Base(caFile)),
		"tu build de debug debe confiar en las CA de usuario (debug-overrides en network security config): ver \"Emulador de Android\" en el README",
		"Ctrl+C quita el proxy del emulador; si mapproxy se cierra de golpe, quítalo con: " + e.removeProxyCommand(),
	}
	if listMode {
		return append(steps, "modo lista: al agregar o quitar sitios se reemite la CA y hay que reinstalarla en el emulador (vuelve a ejecutar mapproxy -android para copiarla)")
	}
	// First: changing the sites reissues the CA, so it goes before installing it.
	advice := "antes de instalar la CA, limita la intercepción a los sitios de tu app (las apps del sistema y los servicios de Google no confían en las CA de usuario y fallan si se intercepta todo): en \"Sitios y reglas\" apaga \"Interceptar todos los sitios\", agrega tus dominios y vuelve a ejecutar mapproxy -android para copiar la CA nueva"
	steps = append([]string{advice}, steps...)
	return steps
}
