package models

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestIsValidAppName pins the Kubernetes object-name grammar an Argo CD Application
// name follows. Anything outside it cannot name a real Application, and a "/" or ".."
// would let a scoped credential reach another application's API path.
func TestIsValidAppName(t *testing.T) {
	tests := []struct {
		name  string
		app   string
		valid bool
	}{
		{name: "plain name", app: "app", valid: true},
		{name: "dashes and digits", app: "team-checkout-2", valid: true},
		{name: "dotted subdomain", app: "team.checkout", valid: true},
		{name: "single character", app: "a", valid: true},
		{name: "at the length cap", app: strings.Repeat("a", MaxAppNameLength), valid: true},

		{name: "empty", app: "", valid: false},
		{name: "over the length cap", app: strings.Repeat("a", MaxAppNameLength+1), valid: false},
		{name: "uppercase", app: "Checkout", valid: false},
		{name: "underscore", app: "app_v2", valid: false},
		{name: "leading dash", app: "-app", valid: false},
		{name: "trailing dash", app: "app-", valid: false},
		{name: "leading dot", app: ".app", valid: false},
		{name: "trailing dot", app: "app.", valid: false},
		{name: "empty label", app: "a..b", valid: false},
		{name: "label ending in a dash", app: "team-.app", valid: false},
		{name: "dot", app: ".", valid: false},
		{name: "dot dot", app: "..", valid: false},
		{name: "slash", app: "team/app", valid: false},
		{name: "prefix followed by a traversal", app: "team-/../victim", valid: false},
		{name: "percent-encoded slash", app: "team-%2Fvictim", valid: false},
		{name: "backslash", app: `team-\victim`, valid: false},
		{name: "query", app: "app?refresh=hard", valid: false},
		{name: "whitespace", app: "app ", valid: false},
		{name: "newline", app: "app\n", valid: false},
		{name: "non-ASCII letter", app: "äpp", valid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, IsValidAppName(tt.app))
		})
	}
}
