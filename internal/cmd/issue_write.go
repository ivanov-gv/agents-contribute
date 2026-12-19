package cmd

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ivanov-gv/contribute/internal/service/issue"
)

const issueWriteArgCount = 2

func (a *app) newIssueCreateCmd() *cobra.Command {
	var title string
	var body string
	var bodyFile string
	var typeName string
	var milestone string
	var labels []string
	var parent string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an issue",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validate required fields and body sources.
			if strings.TrimSpace(title) == "" {
				return fmt.Errorf("%w [title=%q]", ErrIssueTitleRequired, title)
			}
			bodyChanged := cmd.Flags().Changed("body")
			bodyFileChanged := cmd.Flags().Changed("body-file")
			if bodyChanged && bodyFileChanged {
				return fmt.Errorf("%w [body-set=%t body-file-set=%t]", ErrIssueBodySourcesExclusive, bodyChanged, bodyFileChanged)
			}
			if !bodyChanged && !bodyFileChanged {
				return fmt.Errorf("%w [body-set=%t body-file-set=%t]", ErrIssueBodyRequired, bodyChanged, bodyFileChanged)
			}
			// Read the body from the selected source.
			if bodyFileChanged {
				if bodyFile == "-" {
					bodyData, readErr := io.ReadAll(cmd.InOrStdin())
					if readErr != nil {
						return fmt.Errorf("io.ReadAll [body-file='-']: %w", readErr)
					}
					body = string(bodyData)
				} else {
					bodyData, readErr := os.ReadFile(bodyFile) //nolint:gosec // the user explicitly selects this body-file path
					if readErr != nil {
						return fmt.Errorf("os.ReadFile [path=%q]: %w", bodyFile, readErr)
					}
					body = string(bodyData)
				}
			}
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("%w [body=blank]", ErrIssueBodyBlank)
			}
			// Validate optional issue metadata.
			if cmd.Flags().Changed("type") && strings.TrimSpace(typeName) == "" {
				return fmt.Errorf("%w [type=%q]", ErrIssueTypeNameRequired, typeName)
			}
			if cmd.Flags().Changed("milestone") && strings.TrimSpace(milestone) == "" {
				return fmt.Errorf("%w [milestone=%q]", ErrMilestoneNameRequired, milestone)
			}

			parentNumber := 0
			if cmd.Flags().Changed("parent") {
				var err error
				parentNumber, err = parseIssueNumber(parent)
				if err != nil {
					return fmt.Errorf("parseIssueNumber [parent=%q]: %w", parent, err)
				}
			}

			// Create the issue and print its URL before applying optional metadata.
			created, err := a.issueService.Create(issue.CreateOptions{
				Title:     title,
				Body:      body,
				Labels:    labels,
				Milestone: milestone,
			})
			if err != nil {
				return fmt.Errorf("issueService.Create [title=%q]: %w", title, err)
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), created.URL); err != nil {
				return fmt.Errorf("fmt.Fprintln [output='issue URL']: %w", err)
			}
			if typeName != "" {
				if err := a.issueService.SetType(created.Number, typeName); err != nil {
					return fmt.Errorf("issueService.SetType after create [issue=%d type=%q]: %w", created.Number, typeName, err)
				}
			}
			if parentNumber != 0 {
				if err := a.issueService.SetParent(created.Number, parentNumber); err != nil {
					return fmt.Errorf("issueService.SetParent after create [child=%d parent=%d]: %w", created.Number, parentNumber, err)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&title, "title", "", "Issue title")
	cmd.Flags().StringVar(&body, "body", "", "Issue body")
	cmd.Flags().StringVar(&bodyFile, "body-file", "", "Read issue body from a file, or - for stdin")
	cmd.Flags().StringVar(&typeName, "type", "", "Issue type name")
	cmd.Flags().StringVar(&milestone, "milestone", "", "Milestone number or exact title")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Issue label (repeatable)")
	cmd.Flags().StringVar(&parent, "parent", "", "Parent issue number")
	return cmd
}

func (a *app) newIssueSetParentCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-parent <child> <parent>",
		Short: "Set an issue's parent",
		Args:  cobra.ExactArgs(issueWriteArgCount),
		RunE: func(cmd *cobra.Command, args []string) error {
			childNumber, err := parseIssueNumber(args[0])
			if err != nil {
				return fmt.Errorf("parseIssueNumber [child=%q]: %w", args[0], err)
			}
			parentNumber, err := parseIssueNumber(args[1])
			if err != nil {
				return fmt.Errorf("parseIssueNumber [parent=%q]: %w", args[1], err)
			}
			if err := a.issueService.SetParent(childNumber, parentNumber); err != nil {
				return fmt.Errorf("issueService.SetParent [child=%d parent=%d]: %w", childNumber, parentNumber, err)
			}
			return nil
		},
	}
}

func (a *app) newIssueSetTypeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-type <number> <type name>",
		Short: "Set an issue type",
		Args:  cobra.ExactArgs(issueWriteArgCount),
		RunE: func(cmd *cobra.Command, args []string) error {
			number, err := parseIssueNumber(args[0])
			if err != nil {
				return fmt.Errorf("parseIssueNumber [issue=%q]: %w", args[0], err)
			}
			if strings.TrimSpace(args[1]) == "" {
				return fmt.Errorf("%w [type=%q]", ErrIssueTypeNameRequired, args[1])
			}
			if err := a.issueService.SetType(number, args[1]); err != nil {
				return fmt.Errorf("issueService.SetType [issue=%d type=%q]: %w", number, args[1], err)
			}
			return nil
		},
	}
}

func parseIssueNumber(value string) (int, error) {
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("strconv.Atoi [issue-number=%q]: %w", value, err)
	}
	if number <= 0 || strconv.Itoa(number) != value {
		return 0, fmt.Errorf("%w [value=%q]", ErrInvalidIssueNumber, value)
	}
	return number, nil
}
