package constant

const (
	MaxVarcharLength  = 255 // matches the VARCHAR(255) columns
	MaxPasswordBytes  = 72  // bcrypt ignores every byte after the 72nd
	MinPasswordLength = 6

	// A NUL character as written in JSON; PostgreSQL text columns reject it.
	EscapedNUL = `\u0000`
)
