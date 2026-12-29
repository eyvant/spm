package app

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/eyvant/spm/internal/runtime/common"
)

// useNamespace selects namespace for one test and restores the default.
func useNamespace(t *testing.T, name string) {
	t.Helper()
	previous := namespace
	namespace = name
	t.Cleanup(func() { namespace = previous })
}

// Two installations' services of one name keep separate Linux logs.
func TestNamespaceLinuxLogs(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	useNamespace(t, "eyvant")
	if got, err := defaultLinuxLogRoot(true); err != nil || got != "/var/log/spm_eyvant" {
		t.Errorf("system log root = %q, %v", got, err)
	}
	if got, err := defaultLinuxLogRoot(false); err != nil || got != filepath.Join(home, ".local", "state", "spm_eyvant", "services") {
		t.Errorf("user log root = %q, %v", got, err)
	}
	if got := logUnitProperties(startOptions{name: "host", restart: "no"}, true); got != "LogsDirectory=spm_eyvant/host\n" {
		t.Errorf("unit settings = %q", got)
	}
}

func TestParseGlobalOptions(t *testing.T) {
	t.Setenv(common.NamespaceEnv, "")
	for _, test := range []struct {
		args      []string
		system    bool
		namespace string
		rest      []string
	}{
		{args: []string{"list"}, rest: []string{"list"}},
		{args: []string{"--system", "list"}, system: true, rest: []string{"list"}},
		{args: []string{"--namespace", "eyvant", "list"}, namespace: "eyvant", rest: []string{"list"}},
		{args: []string{"--namespace=eyvant", "--system", "logs", "api"}, system: true, namespace: "eyvant", rest: []string{"logs", "api"}},
		{args: []string{"--system", "--namespace", "eyvant", "start", "--", "app", "--namespace", "x"}, system: true, namespace: "eyvant", rest: []string{"start", "--", "app", "--namespace", "x"}},
		{args: nil},
	} {
		options, rest, err := parseGlobalOptions(test.args)
		if err != nil {
			t.Fatalf("parseGlobalOptions(%q) = %v", test.args, err)
		}
		if options.system != test.system || options.namespace != test.namespace || !reflect.DeepEqual(rest, test.rest) {
			t.Fatalf("parseGlobalOptions(%q) = %+v %q", test.args, options, rest)
		}
	}
	for _, args := range [][]string{{"--namespace"}, {"--namespace", "Bad", "list"}, {"--namespace=a-b", "list"}} {
		if _, _, err := parseGlobalOptions(args); err == nil {
			t.Fatalf("parseGlobalOptions(%q) accepted an invalid namespace", args)
		}
	}
}

func TestParseGlobalOptionsReadsNamespaceFromEnvironment(t *testing.T) {
	t.Setenv(common.NamespaceEnv, "eyvant")
	options, _, err := parseGlobalOptions([]string{"list"})
	if err != nil || options.namespace != "eyvant" {
		t.Fatalf("namespace from environment = %q, %v", options.namespace, err)
	}
	// The option wins, and an empty one selects the default namespace.
	options, _, err = parseGlobalOptions([]string{"--namespace=", "list"})
	if err != nil || options.namespace != "" {
		t.Fatalf("explicit default namespace = %q, %v", options.namespace, err)
	}
	t.Setenv(common.NamespaceEnv, "Bad")
	if err := Run([]string{"list"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "invalid namespace") {
		t.Fatalf("Run with an invalid SPM_NAMESPACE = %v", err)
	}
}

func TestNamespacedSystemdNames(t *testing.T) {
	useNamespace(t, "eyvant")
	for _, test := range [][2]string{
		{unitName("host"), "spm_eyvant-host.service"},
		{templateUnitName("host"), "spm_eyvant-host@.service"},
		{instanceUnitName("host", 2), "spm_eyvant-host@2.service"},
		{scheduleTimerName("job"), "spm_eyvant-job.timer"},
		{cronRestartServiceName("host"), "spm_eyvant-host.cron-restart.service"},
		{cronRestartTimerName("host"), "spm_eyvant-host.cron-restart.timer"},
		{healthServiceName("host"), "spm_eyvant-host.health.service"},
		{healthTimerName("host"), "spm_eyvant-host.health.timer"},
		{healthRecoveryName("host"), "spm_eyvant-host.health-recover.service"},
		{unitLabel("spm_eyvant-host@2.service"), "host@2"},
	} {
		if got, want := test[0], test[1]; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// Units of two namespaces share the systemd unit directory; each namespace
// lists only its own.
func TestManagedNamesListOnlyTheirNamespace(t *testing.T) {
	directory := localTempDir(t)
	write := func(filename string) {
		if err := os.WriteFile(filepath.Join(directory, filename), []byte("unit"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("spm-api.service")
	write("spm-eyvant-host.service")
	write("spm_eyvant-host.service")
	write("spm_eyvant-worker@.service")
	write("spm_eyvant2-other.service")
	a := &application{runner: &fakeRunner{}, stdout: io.Discard, stderr: io.Discard, unitDir: directory}

	names, err := a.managedNames()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"api", "eyvant-host"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("default namespace lists %v, want %v", names, want)
	}
	useNamespace(t, "eyvant")
	names, err = a.managedNames()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"host", "worker"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("namespace eyvant lists %v, want %v", names, want)
	}
}

// The MCP server's calls keep its namespace even when SPM_NAMESPACE names
// another one.
func TestMCPCallsKeepTheServerNamespace(t *testing.T) {
	t.Setenv(common.NamespaceEnv, "other")
	useNamespace(t, "")
	if _, err := runSPMForMCP(false, "version"); err != nil {
		t.Fatal(err)
	}
	if namespace != "" {
		t.Fatalf("namespace after an MCP call = %q, want the default", namespace)
	}
}
