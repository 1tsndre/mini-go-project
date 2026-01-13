package upload

import "errors"

// ErrInvalidFile means the client sent a bad file (400), not that saving it failed (500).
var ErrInvalidFile = errors.New("invalid file")
