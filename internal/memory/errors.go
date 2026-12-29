package memory

import "errors"

var (
	errNoModel               = errors.New("no model configured for summarization")
	errEmptySummary          = errors.New("model returned empty summary")
	errInvalidSummary        = errors.New("model returned summary in invalid format")
	errNoSummaryToolCall     = errors.New("model did not call submit_summary")
	errNoFileRewriteToolCall = errors.New("model did not call submit_file_rewrite")
)
