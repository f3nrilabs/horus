package store

import (
	"errors"

	sqlite "modernc.org/sqlite"
)

// ErrEmailTaken is returned by CreateUser when the email address is already
// registered (a UNIQUE constraint violation). The register handler maps it to
// a 409 so a concurrent duplicate registration never surfaces as a 500.
var ErrEmailTaken = errors.New("email already registered")

// IsUniqueConstraint reports whether err is a SQLite UNIQUE/PRIMARY-KEY
// constraint violation. It inspects the driver error code, masking the extended
// code so both SQLITE_CONSTRAINT (19) and SQLITE_CONSTRAINT_UNIQUE (2067) match.
func IsUniqueConstraint(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		return se.Code()&0xff == 19 // SQLITE_CONSTRAINT
	}
	return false
}
