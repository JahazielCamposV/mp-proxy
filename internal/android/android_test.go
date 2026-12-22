package android

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Every command sent after get-serialno names that device.
const (
	stateCmd  = "get-state"
	serialCmd = "get-serialno"
	onDevice  = "-s emulator-5554 "
	setCmd    = onDevice + "shell settings put global http_proxy 10.0.2.2:9001"
	pushCmd   = onDevice + "push dir/mapproxy-ca.crt /sdcard/Download/mapproxy-ca.crt"
	openCmd   = onDevice + "shell am start -a android.settings.SECURITY_SETTINGS"
	removeCmd = onDevice + "shell settings put global http_proxy :0"
	kernelCmd = onDevice + "shell getprop ro.kernel.qemu"
	bootCmd   = onDevice + "shell getprop ro.boot.qemu"
)

const sleepCall = "sleep 2s"

// fakeADB records every adb call and wait, and fails the calls listed in fail or flaky.
type fakeADB struct {
	calls []string
	state string
	// serial is the output of get-serialno; nil is emulator-5554
	serial *string
	props  map[string]string // output of each getprop; nil is an emulator
	fail   map[string]error
	flaky  map[string]int // how many times each command fails before it works
}

// recordSleeps replaces the wait between attempts with an entry in calls, so no test really waits.
func (f *fakeADB) recordSleeps(t *testing.T) {
	original := sleep
	t.Cleanup(func() { sleep = original })
	sleep = func(d time.Duration) { f.calls = append(f.calls, "sleep "+d.String()) }
}

func (f *fakeADB) run(args ...string) (string, error) {
	cmd := strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	if err := f.fail[cmd]; err != nil {
		return "", err
	}
	if f.flaky[cmd] > 0 {
		f.flaky[cmd]--
		return "", errors.New("remote couldn't create file: Operation not permitted")
	}
	if cmd == stateCmd {
		return f.state, nil
	}
	if cmd == serialCmd {
		if f.serial == nil {
			return "emulator-5554\r\n", nil
		}
		return *f.serial, nil
	}
	if cmd == kernelCmd || cmd == bootCmd {
		if f.props == nil {
			return "1\r\n", nil
		}
		return f.props[cmd], nil
	}
	return "", nil
}

func TestSetup(t *testing.T) {
	boom := errors.New("boom")
	blank, unknown := "\r\n", "unknown\n"
	cases := []struct {
		name      string
		state     string
		serial    *string
		fail      map[string]error
		props     map[string]string
		wantCalls []string
		wantErr   []string
	}{
		{
			name: "success", state: "device\n",
			wantCalls: []string{stateCmd, serialCmd, kernelCmd, pushCmd, setCmd, openCmd},
		},
		{
			name: "settings screen failure is not fatal", state: "device\n",
			fail:      map[string]error{openCmd: boom},
			wantCalls: []string{stateCmd, serialCmd, kernelCmd, pushCmd, setCmd, openCmd},
		},
		{
			name:      "no device",
			fail:      map[string]error{stateCmd: errors.New("error: no devices/emulators found")},
			wantCalls: []string{stateCmd},
			wantErr:   []string{"ningún dispositivo", "emulador"},
		},
		{
			name:      "several devices",
			fail:      map[string]error{stateCmd: errors.New("error: more than one device/emulator")},
			wantCalls: []string{stateCmd},
			wantErr:   []string{"más de un dispositivo", "ANDROID_SERIAL"},
		},
		{
			name: "device not ready", state: "offline\n",
			wantCalls: []string{stateCmd},
			wantErr:   []string{"ningún dispositivo", "offline"},
		},
		{
			name: "serial cannot be read", state: "device\n",
			fail:      map[string]error{serialCmd: boom},
			wantCalls: []string{stateCmd, serialCmd},
			wantErr:   []string{"número de serie", "boom"},
		},
		{
			name: "empty serial", state: "device\n", serial: &blank,
			wantCalls: []string{stateCmd, serialCmd},
			wantErr:   []string{"número de serie"},
		},
		{
			name: "unknown serial", state: "device\n", serial: &unknown,
			wantCalls: []string{stateCmd, serialCmd},
			wantErr:   []string{"número de serie", "unknown"},
		},
		{
			name: "emulator known only by ro.boot.qemu", state: "device\n",
			props:     map[string]string{kernelCmd: "\r\n", bootCmd: "1\n"},
			wantCalls: []string{stateCmd, serialCmd, kernelCmd, bootCmd, pushCmd, setCmd, openCmd},
		},
		{
			name: "physical phone is refused", state: "device\n",
			props:     map[string]string{kernelCmd: "\r\n", bootCmd: "0\r\n"},
			wantCalls: []string{stateCmd, serialCmd, kernelCmd, bootCmd},
			wantErr:   []string{"-android solo funciona con el emulador"},
		},
		{
			name: "cannot tell whether it is an emulator", state: "device\n",
			fail:      map[string]error{kernelCmd: boom},
			wantCalls: []string{stateCmd, serialCmd, kernelCmd},
			wantErr:   []string{"emulador", "boom"},
		},
		{
			name: "set proxy fails", state: "device\n",
			fail:      map[string]error{setCmd: boom},
			wantCalls: []string{stateCmd, serialCmd, kernelCmd, pushCmd, setCmd, removeCmd},
			wantErr:   []string{"configurar el proxy", "boom"},
		},
		{
			name: "set proxy and its removal fail", state: "device\n",
			fail:      map[string]error{setCmd: boom, removeCmd: errors.New("gone")},
			wantCalls: []string{stateCmd, serialCmd, kernelCmd, pushCmd, setCmd, removeCmd},
			wantErr:   []string{"boom", "gone", "adb " + removeCmd},
		},
		{
			name: "push gives up and removes the proxy", state: "device\n",
			fail:      map[string]error{pushCmd: boom},
			wantCalls: slices.Concat([]string{stateCmd, serialCmd, kernelCmd}, failedPushes(), []string{removeCmd}),
			wantErr:   []string{"copiar la CA", "boom"},
		},
		{
			name: "push and proxy removal fail", state: "device\n",
			fail:      map[string]error{pushCmd: boom, removeCmd: errors.New("gone")},
			wantCalls: slices.Concat([]string{stateCmd, serialCmd, kernelCmd}, failedPushes(), []string{removeCmd}),
			wantErr:   []string{"boom", "gone", "adb " + removeCmd},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeADB{state: tc.state, serial: tc.serial, props: tc.props, fail: tc.fail}
			f.recordSleeps(t)
			emulator, err := Setup(f.run, 9001, "dir/mapproxy-ca.crt")
			if (emulator == nil) != (tc.wantErr != nil) {
				t.Errorf("emulator = %v with error %v", emulator, err)
			}
			if !slices.Equal(f.calls, tc.wantCalls) {
				t.Errorf("adb calls = %q, want %q", f.calls, tc.wantCalls)
			}
			if tc.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, want := range tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want it to mention %q", err, want)
				}
			}
		})
	}
}

// failedPushes is what a push that never works looks like: 10 attempts with a wait between them.
func failedPushes() []string {
	calls := []string{pushCmd}
	for range 9 {
		calls = append(calls, sleepCall, pushCmd)
	}
	return calls
}

func TestSetupWaitsForTheStorage(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := &fakeADB{state: "device\n", flaky: map[string]int{pushCmd: 2}}
	f.recordSleeps(t)

	if _, err := Setup(f.run, 9001, "dir/mapproxy-ca.crt"); err != nil {
		t.Fatal(err)
	}
	want := []string{stateCmd, serialCmd, kernelCmd, pushCmd, sleepCall, pushCmd, sleepCall, pushCmd, setCmd, openCmd}
	if !slices.Equal(f.calls, want) {
		t.Errorf("adb calls = %q, want %q", f.calls, want)
	}
	if got := strings.Count(logged.String(), "esperando el almacenamiento del emulador"); got != 1 {
		t.Errorf("waiting message logged %d times, want 1:\n%s", got, logged.String())
	}
}

// connected returns the emulator of a successful Setup and forgets the calls Setup made.
func connected(t *testing.T, f *fakeADB) *Emulator {
	t.Helper()
	f.state = "device\n"
	emulator, err := Setup(f.run, 9001, "dir/mapproxy-ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return emulator
}

func TestRestoreIsIdempotent(t *testing.T) {
	f := &fakeADB{}
	emulator := connected(t, f)
	for range 2 {
		if err := emulator.Restore(); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{removeCmd, removeCmd}; !slices.Equal(f.calls, want) {
		t.Fatalf("adb calls = %q, want %q", f.calls, want)
	}
}

func TestRestoreFailureTellsTheManualCommand(t *testing.T) {
	f := &fakeADB{}
	emulator := connected(t, f)
	f.fail = map[string]error{removeCmd: errors.New("gone")}
	err := emulator.Restore()
	if err == nil || !strings.Contains(err.Error(), "adb "+removeCmd) || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("error = %v", err)
	}
}

func TestNextSteps(t *testing.T) {
	emulator := connected(t, &fakeADB{})
	for _, listMode := range []bool{false, true} {
		text := strings.Join(emulator.NextSteps("dir/mapproxy-ca.crt", listMode), "\n")
		for _, want := range []string{"Certificado de CA", "mapproxy-ca.crt", "Descargas", "debug-overrides", "README", "adb " + removeCmd} {
			if !strings.Contains(text, want) {
				t.Errorf("listMode=%v: steps do not mention %q:\n%s", listMode, want, text)
			}
		}
		if got := strings.Contains(text, "Interceptar todos los sitios"); got == listMode {
			t.Errorf("listMode=%v: advice to limit interception present = %v", listMode, got)
		}
		if !strings.Contains(text, "Seguridad y privacidad → Más seguridad y privacidad") {
			t.Errorf("listMode=%v: steps lack the Android 14 menu path:\n%s", listMode, text)
		}
		if got := strings.Contains(text, "reinstal"); got != listMode {
			t.Errorf("listMode=%v: reinstall warning present = %v", listMode, got)
		}
	}
}

func TestFind(t *testing.T) {
	env := map[string]string{
		"ANDROID_HOME":     "home-sdk",
		"ANDROID_SDK_ROOT": "root-sdk",
		"HOME":             "user",
		"LOCALAPPDATA":     "appdata",
	}
	adbIn := func(sdk, name string) string { return filepath.Join(sdk, "platform-tools", name) }
	home, root := adbIn("home-sdk", "adb"), adbIn("root-sdk", "adb")
	mac := adbIn(filepath.Join("user", "Library", "Android", "sdk"), "adb")
	linux := adbIn(filepath.Join("user", "Android", "Sdk"), "adb")
	windows := adbIn(filepath.Join("appdata", "Android", "Sdk"), "adb.exe")

	cases := []struct {
		name   string
		goos   string
		onPath string
		files  []string
		want   string
	}{
		{"PATH wins", "darwin", "/bin/adb", []string{home}, "/bin/adb"},
		{"ANDROID_HOME before ANDROID_SDK_ROOT", "darwin", "", []string{home, root, mac}, home},
		{"ANDROID_SDK_ROOT before default", "darwin", "", []string{root, mac}, root},
		{"macOS default", "darwin", "", []string{mac, linux}, mac},
		{"Linux default", "linux", "", []string{mac, linux}, linux},
		{"Windows default", "windows", "", []string{windows}, windows},
		{"not found", "linux", "", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lookPath := func(string) (string, error) {
				if tc.onPath == "" {
					return "", errors.New("not on PATH")
				}
				return tc.onPath, nil
			}
			isFile := func(p string) bool { return slices.Contains(tc.files, p) }
			got, err := find(tc.goos, func(k string) string { return env[k] }, lookPath, isFile)
			if got != tc.want {
				t.Fatalf("path = %q, want %q", got, tc.want)
			}
			if (err != nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), "ANDROID_HOME")) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

// With unset variables there must be no relative candidates such as "platform-tools/adb".
func TestFindIgnoresUnsetVariables(t *testing.T) {
	lookPath := func(string) (string, error) { return "", errors.New("not on PATH") }
	for _, goos := range []string{"darwin", "linux", "windows"} {
		got, err := find(goos, func(string) string { return "" }, lookPath, func(string) bool { return true })
		if err == nil {
			t.Fatalf("%s: found %q with no environment", goos, got)
		}
	}
}

func TestMain(m *testing.M) {
	// Stands in for the adb binary in TestNewRunner: the runner executes this test binary.
	if os.Getenv("FAKE_ADB") == "1" {
		fmt.Printf("args=%q", os.Args[1:])
		if os.Args[len(os.Args)-1] == "fail" {
			fmt.Fprint(os.Stderr, "error: no devices/emulators found")
			os.Exit(1)
		}
		fmt.Fprint(os.Stderr, "* daemon started successfully")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestNewRunner(t *testing.T) {
	t.Setenv("FAKE_ADB", "1")
	run := NewRunner(os.Args[0])
	out, err := run("push", "a file; rm x", "/sdcard/x")
	if err != nil || out != `args=["push" "a file; rm x" "/sdcard/x"]` {
		t.Fatalf("out = %q, err = %v: want stdout only and each argument untouched", out, err)
	}
	if _, err := run("fail"); err == nil || !strings.Contains(err.Error(), "no devices/emulators found") {
		t.Fatalf("error = %v, want adb's stderr", err)
	}
}
