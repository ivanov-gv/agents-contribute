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

func TestIssueSetParentCmd(t *testing.T) {
	testCases := []struct {
		name             string
		arguments        []string
		wantParent       [][2]int
		wantError        error
		wantCommandError bool
	}{
		{name: "success", arguments: []string{"43", "42"}, wantParent: [][2]int{{43, 42}}},
		{name: "invalid child number", arguments: []string{"0", "42"}, wantError: ErrInvalidIssueNumber},
		{name: "invalid parent number", arguments: []string{"43", "0"}, wantError: ErrInvalidIssueNumber},
		{name: "missing argument", arguments: []string{"43"}, wantCommandError: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			issueService := &issueServiceStub{}
			command := (&app{issueService: issueService}).newIssueCmd()
			command.SetArgs(append([]string{"set-parent"}, testCase.arguments...))
			command.SilenceErrors = true
			command.SilenceUsage = true

			err := command.Execute()
			if testCase.wantError != nil {
				require.ErrorIs(t, err, testCase.wantError)
			} else if testCase.wantCommandError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, testCase.wantParent, issueService.parentCalls)
		})
	}
}

func TestIssueSetTypeCmd(t *testing.T) {
	testCases := []struct {
		name             string
		arguments        []string
		wantTypeNumbers  []int
		wantTypes        []string
		wantError        error
		wantCommandError bool
	}{
		{name: "success", arguments: []string{"43", "Feature"}, wantTypeNumbers: []int{43}, wantTypes: []string{"Feature"}},
		{name: "invalid issue number", arguments: []string{"0", "Feature"}, wantError: ErrInvalidIssueNumber},
		{name: "blank type name", arguments: []string{"43", " \t"}, wantError: ErrIssueTypeNameRequired},
		{name: "missing argument", arguments: []string{"43"}, wantCommandError: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			issueService := &issueServiceStub{}
			command := (&app{issueService: issueService}).newIssueCmd()
			command.SetArgs(append([]string{"set-type"}, testCase.arguments...))
			command.SilenceErrors = true
			command.SilenceUsage = true

			err := command.Execute()
			if testCase.wantError != nil {
				require.ErrorIs(t, err, testCase.wantError)
			} else if testCase.wantCommandError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, testCase.wantTypeNumbers, issueService.typeNumbers)
			assert.Equal(t, testCase.wantTypes, issueService.typeCalls)
		})
	}
}
