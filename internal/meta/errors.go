package meta

import "errors"

var errNotFound = errors.New("title not found")

// IsNotFound reports a missing title.
func IsNotFound(err error) bool { return errors.Is(err, errNotFound) }
