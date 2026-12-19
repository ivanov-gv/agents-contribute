package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ivanov-gv/contribute/internal/service/issue"
)

type issueServiceStub struct {
	created       issue.CreatedIssue
	createOptions issue.CreateOptions
	createErr     error
	createCalls   int
	setTypeErr    error
	setParentErr  error
	typeNumbers   []int
	typeCalls     []string
	parentCalls   [][2]int
}

func (s *issueServiceStub) Get(int) (*issue.Info, error) {
	return nil, nil
}

func (s *issueServiceStub) List(int, []string) ([]issue.ListItem, error) {
	return nil, nil
}

func (s *issueServiceStub) Create(options issue.CreateOptions) (issue.CreatedIssue, error) {
	s.createCalls++
	s.createOptions = options
	return s.created, s.createErr
}

func (s *issueServiceStub) SetParent(childNumber, parentNumber int) error {
	s.parentCalls = append(s.parentCalls, [2]int{childNumber, parentNumber})
	return s.setParentErr
}

func (s *issueServiceStub) SetType(number int, typeName string) error {
	s.typeNumbers = append(s.typeNumbers, number)
	s.typeCalls = append(s.typeCalls, typeName)
	return s.setTypeErr
}

func TestIssueCreateCmd_PassesAllOptions(t *testing.T) {
	issueService := &issueServiceStub{created: issue.CreatedIssue{Number: 42, URL: "https://github.com/testowner/testrepo/issues/42"}}
	command := (&app{issueService: issueService}).newIssueCmd()
	command.SetArgs([]string{
		"create", "--title", "Add feature", "--body", "Issue body", "--type", "Feature",
		"--milestone", "Sprint 2", "--label", "enhancement", "--label", "needs triage", "--parent", "7",
	})
	var output bytes.Buffer
	command.SetOut(&output)

	err := command.Execute()
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/testowner/testrepo/issues/42\n", output.String())
	assert.Equal(t, issue.CreateOptions{
		Title:     "Add feature",
		Body:      "Issue body",
		Labels:    []string{"enhancement", "needs triage"},
		Milestone: "Sprint 2",
	}, issueService.createOptions)
	assert.Equal(t, []string{"Feature"}, issueService.typeCalls)
	assert.Equal(t, [][2]int{{42, 7}}, issueService.parentCalls)
}

func TestIssueCreateCmd_ReadsBodyFromStdin(t *testing.T) {
	issueService := &issueServiceStub{created: issue.CreatedIssue{Number: 42, URL: "https://github.com/testowner/testrepo/issues/42"}}
	command := (&app{issueService: issueService}).newIssueCmd()
	command.SetArgs([]string{"create", "--title", "From stdin", "--body-file", "-"})
	command.SetIn(strings.NewReader("stdin body"))
	command.SetOut(&bytes.Buffer{})

	require.NoError(t, command.Execute())
	assert.Equal(t, "stdin body", issueService.createOptions.Body)
}

func TestIssueCreateCmd_PreservesURLWhenSettingTypeFails(t *testing.T) {
	issueService := &issueServiceStub{
		created:    issue.CreatedIssue{Number: 42, URL: "https://github.com/testowner/testrepo/issues/42"},
		setTypeErr: errors.New("type update failed"),
	}
	command := (&app{issueService: issueService}).newIssueCmd()
	command.SetArgs([]string{"create", "--title", "Add feature", "--body", "Issue body", "--type", "Feature"})
	command.SilenceUsage = true
	var output bytes.Buffer
	var errorOutput bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&errorOutput)

	err := command.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "issueService.SetType after create")
	assert.Equal(t, "https://github.com/testowner/testrepo/issues/42\n", output.String())
	assert.Contains(t, errorOutput.String(), "issueService.SetType after create")
	assert.Equal(t, 1, commandExitCode(err))
	assert.Empty(t, issueService.parentCalls)
}

func TestIssueCreateCmd_PreservesURLWhenSettingParentFails(t *testing.T) {
	issueService := &issueServiceStub{
		created:      issue.CreatedIssue{Number: 42, URL: "https://github.com/testowner/testrepo/issues/42"},
		setParentErr: errors.New("parent update failed"),
	}
	command := (&app{issueService: issueService}).newIssueCmd()
	command.SetArgs([]string{"create", "--title", "Add feature", "--body", "Issue body", "--parent", "7"})
	command.SilenceUsage = true
	var output bytes.Buffer
	var errorOutput bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&errorOutput)

	err := command.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "issueService.SetParent after create")
	assert.Equal(t, "https://github.com/testowner/testrepo/issues/42\n", output.String())
	assert.Contains(t, errorOutput.String(), "issueService.SetParent after create")
	assert.Equal(t, 1, commandExitCode(err))
}

func TestIssueCreateCmd_RejectsBlankBody(t *testing.T) {
	testCases := []struct {
		name     string
		bodyFlag string
		body     string
		stdin    string
		bodyFile bool
	}{
		{name: "body flag", bodyFlag: "--body", body: " \t\n"},
		{name: "body file", bodyFlag: "--body-file", body: " \t\n", bodyFile: true},
		{name: "stdin", bodyFlag: "--body-file", stdin: " \t\n"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			issueService := &issueServiceStub{}
			command := (&app{issueService: issueService}).newIssueCmd()
			arguments := []string{"create", "--title", "Blank body"}
			if testCase.bodyFile {
				bodyPath := filepath.Join(t.TempDir(), "body.txt")
				require.NoError(t, os.WriteFile(bodyPath, []byte(testCase.body), 0o600))
				arguments = append(arguments, testCase.bodyFlag, bodyPath)
			} else if testCase.bodyFlag == "--body-file" {
				arguments = append(arguments, testCase.bodyFlag, "-")
			} else {
				arguments = append(arguments, testCase.bodyFlag, testCase.body)
			}
			command.SetArgs(arguments)
			command.SetIn(strings.NewReader(testCase.stdin))
			command.SilenceUsage = true
			command.SetOut(&bytes.Buffer{})
			var errorOutput bytes.Buffer
			command.SetErr(&errorOutput)

			err := command.Execute()
			require.Error(t, err)
			require.ErrorIs(t, err, ErrIssueBodyBlank)
			assert.Zero(t, issueService.createCalls)
			assert.NotEmpty(t, strings.TrimSpace(errorOutput.String()))
			assert.NotContains(t, strings.TrimSpace(errorOutput.String()), "\n")
		})
	}
}

func TestParseIssueNumber(t *testing.T) {
	testCases := []struct {
		name             string
		value            string
		want             int
		wantInvalidError bool
		wantParseError   bool
	}{
		{name: "positive", value: "42", want: 42},
		{name: "zero", value: "0", wantInvalidError: true},
		{name: "negative", value: "-1", wantInvalidError: true},
		{name: "leading zero", value: "042", wantInvalidError: true},
		{name: "non-ASCII digits", value: "٤٢", wantParseError: true},
		{name: "not a number", value: "issue", wantParseError: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			number, err := parseIssueNumber(testCase.value)
			if testCase.wantInvalidError {
				require.ErrorIs(t, err, ErrInvalidIssueNumber)
				return
			}
			if testCase.wantParseError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, number)
		})
	}
}
