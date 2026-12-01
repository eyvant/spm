package app

import (
	"errors"
	"os"
	"strings"

	"github.com/eyvant/spm/internal/runtime/common"
)

// namespace is the spm namespace this process manages; Run sets it once from
// --namespace or SPM_NAMESPACE. See common.ValidateNamespace.
var namespace string

// nativePrefix prefixes the native names of this namespace's services.
func nativePrefix() string { return common.NativePrefix(namespace) }

// globalOptions are the options given before the command.
type globalOptions struct {
	system    bool
	namespace string
}

// parseGlobalOptions reads --system and --namespace, in either order, from
// the front of args and returns the rest. Without --namespace the namespace
// comes from SPM_NAMESPACE.
func parseGlobalOptions(args []string) (globalOptions, []string, error) {
	options := globalOptions{namespace: os.Getenv(common.NamespaceEnv)}
	for len(args) > 0 {
		switch {
		case args[0] == "--system":
			options.system = true
			args = args[1:]
		case args[0] == "--namespace":
			if len(args) < 2 {
				return options, nil, errors.New("--namespace requires a name")
			}
			options.namespace = args[1]
			args = args[2:]
		case strings.HasPrefix(args[0], "--namespace="):
			options.namespace = strings.TrimPrefix(args[0], "--namespace=")
			args = args[1:]
		default:
			return options, args, common.ValidateNamespace(options.namespace)
		}
	}
	return options, args, common.ValidateNamespace(options.namespace)
}

// namespaceArgs passes this process's namespace on to another spm process.
func namespaceArgs() []string {
	if namespace == "" {
		return nil
	}
	return []string{"--namespace", namespace}
}
