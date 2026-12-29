package memory

import "errors"

var (
	errNoModel                   = errors.New("no model configured for summarization")
	errEmptySummary              = errors.New("model returned empty summary")
	errInvalidSummary            = errors.New("model returned summary in invalid format")
	errMissingFileRewriteMarkers = errors.New("model response missing # START/# END markers")
)
