// Package logref holds Ref, the location of one record in a source session
// log, so packages that share it need not import each other.
package logref

import "time"

// Ref locates one record in a source session log.
type Ref struct {
	Log       string
	Line      int
	Timestamp time.Time
	Record    string
}
