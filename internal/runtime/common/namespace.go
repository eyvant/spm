package common

import "fmt"

// A namespace keeps one spm installation's services apart from every other's
// on the same machine and account. A program that ships its own spm (an
// application that runs its daemon as an spm service, say) uses a namespace
// so the person's own spm neither lists, changes, nor upgrades its services,
// and it touches none of theirs.
//
// The default namespace is the empty string and keeps the names every earlier
// release used, so existing installations stay valid. A named namespace
// replaces the "spm-" prefix of native names with "spm_<namespace>-" and the
// "spm" data directory with "spm_<namespace>". A default name never starts
// with "spm_", and a namespace holds only lowercase letters and digits, so no
// namespace's names fall under another's prefix.

// NamespaceEnv selects the namespace when no --namespace option is given.
const NamespaceEnv = "SPM_NAMESPACE"

const maxNamespaceLength = 32

// ValidateNamespace accepts the default namespace and names of 1 to 32
// lowercase letters and digits that start with a letter.
func ValidateNamespace(namespace string) error {
	if namespace == "" {
		return nil
	}
	if len(namespace) > maxNamespaceLength {
		return fmt.Errorf("namespace %q is longer than %d characters", namespace, maxNamespaceLength)
	}
	for index, r := range namespace {
		letter := r >= 'a' && r <= 'z'
		if !letter && (index == 0 || r < '0' || r > '9') {
			return fmt.Errorf("invalid namespace %q; use lowercase letters and digits, starting with a letter", namespace)
		}
	}
	return nil
}

// NativePrefix prefixes the native name of every unit, task, shortcut, and
// Windows service spm registers in namespace.
func NativePrefix(namespace string) string {
	if namespace == "" {
		return "spm-"
	}
	return "spm_" + namespace + "-"
}

// DataDirName is the name of the directory, below the platform's
// configuration directory, that holds namespace's service records.
func DataDirName(namespace string) string {
	if namespace == "" {
		return "spm"
	}
	return "spm_" + namespace
}

// LaunchdLabelPrefix prefixes every launchd label spm registers in namespace.
func LaunchdLabelPrefix(namespace string) string {
	if namespace == "" {
		return "com.eyvant.spm."
	}
	return "com.eyvant.spm_" + namespace + "."
}
