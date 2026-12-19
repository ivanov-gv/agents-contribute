package workflow

// Run contains the workflow run fields reported by wait-run.
type Run struct {
	Name       string
	Status     string
	Conclusion string
	URL        string
}
