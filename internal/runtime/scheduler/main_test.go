package scheduler

import "testing"

func TestParseDaemonArgs(t *testing.T) {
	root := t.TempDir()
	options, err := parseDaemonArgs([]string{"--root", root, "--domain", "gui/501", "--namespace", "eyvant"})
	if err != nil {
		t.Fatal(err)
	}
	if options.domain != "gui/501" || options.namespace != "eyvant" {
		t.Fatalf("options = %+v", options)
	}
	// Daemons registered before namespaces existed pass none.
	if options, err := parseDaemonArgs([]string{"--root", root}); err != nil || options.namespace != "" {
		t.Fatalf("options without a namespace = %+v, %v", options, err)
	}
	for _, args := range [][]string{
		{"--root", "relative"},
		{"--root", root, "--namespace", "Bad"},
		{"--root", root, "--namespace"},
		{"--root", root, "--other", "x"},
	} {
		if _, err := parseDaemonArgs(args); err == nil {
			t.Fatalf("parseDaemonArgs(%q) accepted invalid arguments", args)
		}
	}
}
