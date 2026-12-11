package decision

// UsageError is a bad flag, environment value or request: nothing was sent. The CLI exits 1.
type UsageError struct{ msg string }

func (e *UsageError) Error() string { return e.msg }

func usage(msg string) error { return &UsageError{msg} }

// Failure is any failure to get answers from a backend; callers fall back. The CLI exits 2.
type Failure struct{ msg string }

func (e *Failure) Error() string { return e.msg }

func failure(msg string) error { return &Failure{msg} }
