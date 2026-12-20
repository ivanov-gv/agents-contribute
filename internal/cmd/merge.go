package cmd

import (
	"context"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/ivanov-gv/contribute/internal/service/pr"
)

const defaultRequiredCheck = "CI gate"

type mergeRunner interface {
	Merge(context.Context, int, pr.MergeOptions) (pr.MergeResult, error)
}

func (a *app) newMergeCmd() *cobra.Command {
	var headSHA string
	var requiredCheck string
	var owner string
	var author string
	var basePrefix string
	var wait bool
	var checkOnly bool

	cmd := &cobra.Command{
		Use:   "merge <pr>",
		Short: "Squash-merge a PR only after its head, author, approval, checks, and base are verified",
		Long:  "Guardedly squash-merge a pull request. --wait polls an incomplete check every 60 seconds, up to 60 times (60 minutes).",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			number, err := strconv.Atoi(args[0])
			if err != nil {
				return fmt.Errorf("strconv.Atoi [pr='%s']: %w", args[0], err)
			}
			if number <= 0 {
				return fmt.Errorf("%w [pr='%s']", ErrInvalidPRNumber, args[0])
			}
			if strconv.Itoa(number) != args[0] {
				return fmt.Errorf("%w [pr='%s']", ErrInvalidPRNumber, args[0])
			}
			if !cmd.Flags().Changed("sha") {
				return fmt.Errorf("%w", ErrHeadSHARequired)
			}
			if !validHeadSHA(headSHA) {
				return fmt.Errorf("%w [sha='%s']", ErrInvalidHeadSHA, headSHA)
			}
			if cmd.Flags().Changed("owner") && owner == "" {
				return fmt.Errorf("%w", pr.ErrOwnerLoginEmpty)
			}

			result, err := a.mergeService.Merge(cmd.Context(), number, pr.MergeOptions{
				HeadSHA:    headSHA,
				Check:      requiredCheck,
				Owner:      owner,
				Author:     author,
				BasePrefix: basePrefix,
				Wait:       wait,
				CheckOnly:  checkOnly,
			})
			if result.Warning != "" {
				if _, printErr := fmt.Fprintln(cmd.ErrOrStderr(), result.Warning); printErr != nil {
					return fmt.Errorf("fmt.Fprintln [output='warning']: %w", printErr)
				}
			}
			if result.Note != "" {
				if _, printErr := fmt.Fprintln(cmd.ErrOrStderr(), result.Note); printErr != nil {
					return fmt.Errorf("fmt.Fprintln [output='note']: %w", printErr)
				}
			}
			if err != nil {
				return fmt.Errorf("mergeService.Merge [number=%d]: %w", number, err)
			}
			if result.MergeSHA != "" {
				if _, printErr := fmt.Fprintln(cmd.OutOrStdout(), result.MergeSHA); printErr != nil {
					return fmt.Errorf("fmt.Fprintln [output='merge SHA']: %w", printErr)
				}
			} else if !checkOnly {
				if _, printErr := fmt.Fprintln(cmd.OutOrStdout(), "merged (SHA unavailable)"); printErr != nil {
					return fmt.Errorf("fmt.Fprintln [output='merge status']: %w", printErr)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&headSHA, "sha", "", "Expected exact PR head commit SHA")
	cmd.Flags().StringVar(&requiredCheck, "check", defaultRequiredCheck, "Required check-run name (legacy commit statuses are not supported); empty disables the required check")
	cmd.Flags().StringVar(&owner, "owner", "", "Reviewer login that must have approved (default: repository owner)")
	cmd.Flags().StringVar(&author, "author", "", "Expected GitHub App author (default: authenticated app)")
	cmd.Flags().StringVar(&basePrefix, "base-prefix", "", "Require the base branch to start with this prefix")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait for an incomplete required check (up to 60 polls)")
	cmd.Flags().BoolVar(&checkOnly, "check-only", false, "Run all checks without merging")

	return cmd
}

func validHeadSHA(headSHA string) bool {
	if len(headSHA) != 40 && len(headSHA) != 64 {
		return false
	}
	for _, character := range headSHA {
		if (character < '0' || character > '9') &&
			(character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}
