package cmd

import "errors"

var (
	ErrInvalidPRNumber = errors.New("PR number must be a positive integer")
	ErrHeadSHARequired = errors.New("--sha is required")
	ErrInvalidHeadSHA  = errors.New("head SHA must contain 7 to 64 hexadecimal characters")
)
