package cmd

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ivanov-gv/contribute/internal/service/pr"
)

const mergeCommandTestSHA = "abcdef1234567890abcdef1234567890abcdef12"

type mergeRunnerFake struct {
	number  int
	options pr.MergeOptions
	result  pr.MergeResult
	err     error
}

func (f *mergeRunnerFake) Merge(_ context.Context, number int, options pr.MergeOptions) (pr.MergeResult, error) {
	f.number = number
	f.options = options
	return f.result, f.err
}

func TestMergeCmd_PassesFlagsAndPrintsResult(t *testing.T) {
	fake := &mergeRunnerFake{result: pr.MergeResult{
		MergeSHA: "merge-commit-sha",
		Warning:  "warning: no required check; merging without CI",
	}}
	cmd := (&app{mergeService: fake}).newMergeCmd()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"42", "--sha", mergeCommandTestSHA, "--check", "", "--owner", "owner", "--author", "app/x", "--base-prefix", "release/", "--wait"})

	err := cmd.Execute()
	require.NoError(t, err)
	assert.Equal(t, 42, fake.number)
	assert.Equal(t, pr.MergeOptions{
		HeadSHA:    mergeCommandTestSHA,
		Check:      "",
		Owner:      "owner",
		Author:     "app/x",
		BasePrefix: "release/",
		Wait:       true,
	}, fake.options)
	assert.Equal(t, "merge-commit-sha\n", stdout.String())
	assert.Equal(t, "warning: no required check; merging without CI\n", stderr.String())
}

func TestMergeCmd_DefaultFlagsAndCheckOnlyNote(t *testing.T) {
	fake := &mergeRunnerFake{result: pr.MergeResult{Note: "note: stacked PR; check-only passed without merging"}}
	cmd := (&app{mergeService: fake}).newMergeCmd()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"42", "--sha", mergeCommandTestSHA, "--check-only"})

	err := cmd.Execute()
	require.NoError(t, err)
	assert.Equal(t, "CI gate", fake.options.Check)
	assert.True(t, fake.options.CheckOnly)
	assert.Empty(t, stdout.String())
	assert.Equal(t, "note: stacked PR; check-only passed without merging\n", stderr.String())
}

func TestMergeCmd_AuthorOverrideForms(t *testing.T) {
	for _, author := range []string{"app/x", "x[bot]"} {
		t.Run(author, func(t *testing.T) {
			fake := &mergeRunnerFake{}
			cmd := (&app{mergeService: fake}).newMergeCmd()
			cmd.SetArgs([]string{"42", "--sha", mergeCommandTestSHA, "--author", author})

			err := cmd.Execute()
			require.NoError(t, err)
			assert.Equal(t, author, fake.options.Author)
		})
	}
}

func TestMergeCmd_RejectsInvalidInputs(t *testing.T) {
	t.Run("non-canonical PR number", func(t *testing.T) {
		cmd := (&app{}).newMergeCmd()
		cmd.SetArgs([]string{"042", "--sha", mergeCommandTestSHA})
		err := cmd.Execute()
		assert.ErrorIs(t, err, ErrInvalidPRNumber)
	})

	t.Run("explicit empty owner", func(t *testing.T) {
		cmd := (&app{mergeService: &mergeRunnerFake{}}).newMergeCmd()
		cmd.SetArgs([]string{"42", "--sha", mergeCommandTestSHA, "--owner", ""})
		err := cmd.Execute()
		assert.ErrorIs(t, err, pr.ErrOwnerLoginEmpty)
	})
}

func TestMergeCmd_RequiresValidSHA(t *testing.T) {
	t.Run("required", func(t *testing.T) {
		cmd := (&app{}).newMergeCmd()
		cmd.SetArgs([]string{"42"})
		err := cmd.Execute()
		assert.ErrorIs(t, err, ErrHeadSHARequired)
	})

	t.Run("hex length", func(t *testing.T) {
		cmd := (&app{}).newMergeCmd()
		cmd.SetArgs([]string{"42", "--sha", "not-a-sha"})
		err := cmd.Execute()
		assert.ErrorIs(t, err, ErrInvalidHeadSHA)
	})
}
