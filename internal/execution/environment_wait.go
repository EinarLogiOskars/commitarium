package execution

import "strings"

const environmentWaitPrefix = "The lead requested approved additions to the managed project environment: "

// EnvironmentWaitReason is why a run waits once its lead asked for packages
// in the project's environment.
func EnvironmentWaitReason(packages []string) string {
	return environmentWaitPrefix + strings.Join(packages, ", ") + ". Review the request before provisioning."
}

// AwaitsEnvironment reports whether a run's reason says it waits for an
// answer to its lead's environment request. A run continued past the
// request waits for something else, and the request is no longer what it
// needs.
func AwaitsEnvironment(reason string) bool {
	return strings.HasPrefix(reason, environmentWaitPrefix)
}
