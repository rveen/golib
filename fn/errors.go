package fn

import "io/fs"

// notFound is the error for a path that names nothing. Its message keeps the
// "404 (...)" form that callers have always seen, and it matches
// fs.ErrNotExist, so a caller can tell "not there" from a real failure with
// errors.Is(err, fs.ErrNotExist) instead of reading the message.
type notFound string

func (e notFound) Error() string { return string(e) }

func (e notFound) Is(target error) bool { return target == fs.ErrNotExist }
