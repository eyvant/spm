package common

import (
	"strings"
	"testing"
)

func TestValidateNamespace(t *testing.T) {
	for _, valid := range []string{"", "a", "eyvant", "app2", strings.Repeat("a", 32)} {
		if err := ValidateNamespace(valid); err != nil {
			t.Errorf("ValidateNamespace(%q) = %v", valid, err)
		}
	}
	for _, invalid := range []string{"2app", "App", "my-app", "my_app", "my.app", "a b", strings.Repeat("a", 33), "é"} {
		if err := ValidateNamespace(invalid); err == nil {
			t.Errorf("ValidateNamespace(%q) accepted an invalid namespace", invalid)
		}
	}
}

// The default namespace keeps the names earlier releases registered.
func TestDefaultNamespaceKeepsExistingNames(t *testing.T) {
	if NativePrefix("") != "spm-" || DataDirName("") != "spm" || LaunchdLabelPrefix("") != "com.eyvant.spm." {
		t.Fatalf("default names changed: %q %q %q", NativePrefix(""), DataDirName(""), LaunchdLabelPrefix(""))
	}
}

// No namespace's names may fall under another's prefix, or one installation
// would list and change the other's services.
func TestNamespacePrefixesDoNotOverlap(t *testing.T) {
	if NativePrefix("eyvant") != "spm_eyvant-" || DataDirName("eyvant") != "spm_eyvant" || LaunchdLabelPrefix("eyvant") != "com.eyvant.spm_eyvant." {
		t.Fatalf("unexpected namespace names: %q %q %q", NativePrefix("eyvant"), DataDirName("eyvant"), LaunchdLabelPrefix("eyvant"))
	}
	namespaces := []string{"", "a", "ab", "eyvant", "eyvant2", "eyvantx"}
	// A service name may start with any letter or digit and contain dots,
	// dashes, and underscores.
	services := []string{"api", "a-api", "_x", "eyvant-host", "2", "b.c"}
	for _, owner := range namespaces {
		for _, service := range services {
			for _, prefixOf := range []func(string) string{NativePrefix, LaunchdLabelPrefix} {
				name := prefixOf(owner) + service
				for _, other := range namespaces {
					if other != owner && strings.HasPrefix(name, prefixOf(other)) {
						t.Errorf("%q of namespace %q falls under namespace %q's prefix %q", name, owner, other, prefixOf(other))
					}
				}
			}
		}
	}
}
