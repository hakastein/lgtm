package workflow_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheReferenceCopyOfTheSDKTypesIsTheEmbeddedOne(t *testing.T) {
	embedded, err := os.ReadFile(filepath.Join("sdk", "lgtm.d.ts"))
	require.NoError(t, err)
	reference, err := os.ReadFile(filepath.Join("..", "..", "skills", "setup-lgtm", "workflows", "lgtm.d.ts"))
	require.NoError(t, err)
	assert.Equal(t, string(embedded), string(reference))
}
