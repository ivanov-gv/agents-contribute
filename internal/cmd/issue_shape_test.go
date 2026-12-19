package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIssueCmd_HasCreateSubcommand(t *testing.T) {
	issueCmd := (&app{}).newIssueCmd()
	createCmd, _, err := issueCmd.Find([]string{"create"})
	require.NoError(t, err)
	assert.Equal(t, "create", createCmd.Name())
}

func TestIssueCmd_HasParentAndTypeSubcommands(t *testing.T) {
	issueCmd := (&app{}).newIssueCmd()

	for _, name := range []string{"set-parent", "set-type"} {
		t.Run(name, func(t *testing.T) {
			command, _, err := issueCmd.Find([]string{name})
			require.NoError(t, err)
			assert.Equal(t, name, command.Name())
		})
	}
}
