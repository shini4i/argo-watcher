package helpers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTrimEntries(t *testing.T) {
	assert.Equal(t, []string{"a", "b c"}, TrimEntries([]string{" a", "", "b c\n", "  "}))
	assert.Nil(t, TrimEntries([]string{" ", ""}))
	assert.Nil(t, TrimEntries(nil))
}
