// Package store manages the append-only event log, sealed segments, and
// per-writer refs under <git-common-dir>/lit/store/.
//
// Store operates over three ports—Files for the active log directory, plus
// Objects and Refs for the bare store repository—each backed by an on-disk
// adapter in production and an in-memory fake in tests. Package store also
// defines CheckoutID, the 128-bit token identifying writer refs and claims.
package store

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
)

// CheckoutID is the 128-bit token naming one writing checkout.
type CheckoutID [16]byte

// The refusals of a checkout id and of its file: text that is not an id,
// and a file not in the id file's form.
var (
	errNotACheckoutID = errors.New("a malformed checkout id")
	errNotIDFileForm  = errors.New("a checkout id file not in its form")
)

// ParseCheckoutID reads a checkout id written as 32 lowercase hex digits,
// the one form String writes, so an id has one spelling.
// Its error names the length, never the text, which is not known to be an
// id and lands on every command event.
func ParseCheckoutID(s string) (CheckoutID, error) {
	id, ok := token(s)
	if !ok {
		return CheckoutID{}, fmt.Errorf("%d bytes that are not a checkout id, 32 lowercase hex digits: %w", len(s), errNotACheckoutID)
	}
	return id, nil
}

// String writes the id as 32 lowercase hex digits.
func (id CheckoutID) String() string { return hex.EncodeToString(id[:]) }

// ReadCheckoutIDFile reads the id file's form (D11), exactly: the id's 32
// lowercase hex digits and one newline. It is FileText's inverse. It
// refuses by length first, and no error carries the file's bytes.
func ReadCheckoutIDFile(b []byte) (CheckoutID, error) {
	if form := 2*len(CheckoutID{}) + 1; len(b) != form {
		return CheckoutID{}, fmt.Errorf("the checkout id file holds %d bytes; its form is %d: %w", len(b), form, errNotIDFileForm)
	}
	text, ok := bytes.CutSuffix(b, []byte("\n"))
	if !ok {
		return CheckoutID{}, fmt.Errorf("the checkout id file does not end in a newline: %w", errNotIDFileForm)
	}
	return ParseCheckoutID(string(text))
}

// FileText is the id in the id file's form, which ReadCheckoutIDFile reads.
func (id CheckoutID) FileText() []byte { return []byte(id.String() + "\n") }
