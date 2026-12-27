// SPDX-License-Identifier: AGPL-3.0-only

// Package pay says what a payment service does for Innkeeper (ADR-0049): it takes money from
// a customer and pays it out to the host. Innkeeper keeps the bills and the books itself.
//
// Two rules hold for whoever writes another service:
//
//   - Money moves in two steps. The first makes a payment that does nothing, and Innkeeper
//     writes its name down before anybody pays it. After a lost answer, it can look at that
//     payment, and never begins a second one for the same thing.
//   - What a service calls or sends by itself is no proof of anything. Innkeeper always asks
//     for the payment again, and books only what fits what it wrote down.
package pay

import (
	"context"
	"errors"
)

var (
	// ErrLater means that nobody can say now, or that the service has too much to do. What
	// was asked for may have happened all the same.
	ErrLater = errors.New("the payment service does not answer now")
	// ErrKey means that the key is not good, or not any more.
	ErrKey = errors.New("the payment service does not take the key")
	// ErrRight means that the key is good, and may not do this.
	ErrRight = errors.New("the key has no right to this")
	// ErrGone means that the service does not have what was asked for.
	ErrGone = errors.New("the payment service does not know this")
)

// Service is an account with a payment service.
type Service interface {
	// Account checks the key, and says whose it is.
	Account(ctx context.Context) (Account, error)
}

// Account is one with a payment service.
type Account struct {
	ID string
	// Name is what the host sees there, and Country where the account is.
	Name, Country string
	// Real says that real money moves with this key.
	Real bool
	// Missing are the rights that the key lacks, by their names.
	Missing []string
}

// Right is one that a key needs.
type Right struct {
	// Name is the service's word for it, and Why what Innkeeper does with it.
	Name, Why string
	// Write says that it changes things, and does not read them alone.
	Write bool
	// Optional is a right for something that not every host uses.
	Optional bool
}
