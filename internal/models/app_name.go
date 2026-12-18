package models

import "regexp"

// MaxAppNameLength is the longest name a Kubernetes object, and so an Argo CD
// Application, may carry.
const MaxAppNameLength = 253

// appNamePattern is the Kubernetes DNS-1123 subdomain grammar: dot-separated labels of
// lowercase letters, digits and inner dashes.
var appNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// IsValidAppName reports whether name can be the name of an Argo CD Application.
// Argo CD's REST API takes the namespace as a separate parameter, so a valid name
// never holds a "/" and always stays one segment of the API path.
func IsValidAppName(name string) bool {
	return len(name) <= MaxAppNameLength && appNamePattern.MatchString(name)
}
