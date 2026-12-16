package aacsyntax

import (
	"errors"
	"fmt"
)

// The classes of errors the parser reports. Every error it returns matches
// exactly one of them with errors.Is.
var (
	// ErrTruncated reports that the data ends before the syntax does: the
	// slice is shorter than the header or than aac_frame_length says, or an
	// element runs past the end of the frame. To tell a slice that is too
	// short from a damaged frame, compare its length with the one
	// ParseADTSHeader returns.
	ErrTruncated = errors.New("aacsyntax: data ends prematurely")
	// ErrSyntax reports a value the syntax or the semantics of AAC-LC forbid.
	ErrSyntax = errors.New("aacsyntax: syntax violation")
	// ErrUnsupported reports a stream that may be valid but is outside the
	// scope of this package, as opposed to a damaged one.
	ErrUnsupported = errors.New("aacsyntax: unsupported stream")
	// ErrLength reports that a block was read up to its terminator without
	// objection, but that bytes remain behind it, or behind the frame.
	ErrLength = errors.New("aacsyntax: length mismatch")
)

// Error is the type of all errors the parser returns.
type Error struct {
	// Kind is ErrTruncated, ErrSyntax, ErrUnsupported or ErrLength.
	Kind error
	// Pos is the bit position at which the problem was noticed, counted like
	// all positions from the first bit of the slice that was parsed. It lies
	// behind the offending field, and for ErrTruncated it may lie behind the
	// end of the data.
	Pos int
	// Detail describes the problem.
	Detail string
}

// Error implements the error interface.
func (e *Error) Error() string {
	return fmt.Sprintf("%v at bit %d: %s", e.Kind, e.Pos, e.Detail)
}

// Unwrap returns Kind, so that errors.Is works with the classes of errors.
func (e *Error) Unwrap() error {
	return e.Kind
}
