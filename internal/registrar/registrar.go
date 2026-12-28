// SPDX-License-Identifier: AGPL-3.0-only

// Package registrar says what a registrar does for Innkeeper (ADR-0053): it registers domains
// for the host's customers, on the host's account. Innkeeper keeps whose a domain is, and
// until when it is paid.
//
// Two rules hold for whoever writes another registrar:
//
//   - What was asked for may have happened although no answer came. So a call that costs money
//     or changes something is made once, and says ErrLater if nobody knows. Whoever asked then
//     looks at the domain before asking again.
//   - What a registrar cannot do, or does not say, is told: ErrCannot, or an empty field that
//     says in its comment what that means. Nothing is made up.
package registrar

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
)

var (
	// ErrLater means that nobody can say now. What was asked for may have happened.
	ErrLater = errors.New("the registrar does not answer now")
	// ErrKey means that the name and the password or key do not belong together, or not any more.
	ErrKey = errors.New("the registrar does not let us in with this name and key")
	// ErrAddress means that the registrar does not take calls from this server's address.
	ErrAddress = errors.New("the registrar takes no calls from the address of this server")
	// ErrMoney means that there is not enough money in the account.
	ErrMoney = errors.New("there is not enough money in the account at the registrar")
	// ErrTaken means that somebody has the domain.
	ErrTaken = errors.New("somebody has this domain")
	// ErrGone means that the domain is not in the account.
	ErrGone = errors.New("this domain is not in the account at the registrar")
	// ErrCode means that the code with which a domain moves is missing or wrong.
	ErrCode = errors.New("the code for moving this domain is wrong")
	// ErrStays means that the domain cannot move now: it is locked, or too young.
	ErrStays = errors.New("this domain cannot move now")
	// ErrRenewed means that the domain was renewed already.
	ErrRenewed = errors.New("this domain is renewed already")
	// ErrEarly means that the registrar takes this only closer to the day on which the domain ends.
	ErrEarly = errors.New("it is too early to renew this domain")
	// ErrPremium means that the domain costs more than others of its ending.
	ErrPremium = errors.New("this domain has a price of its own")
	// ErrCannot means that the registrar does not do this for this ending.
	ErrCannot = errors.New("the registrar does not do this for this ending")
	// ErrRefused means that the registrar looked at it and said no, for the reason in the text.
	ErrRefused = errors.New("the registrar refused this")
)

// Registrar is an account with a registrar. Names are in lowercase and in ASCII, such as
// xn--bcher-kva.example, and endings are without a dot in front, such as co.uk.
type Registrar interface {
	// Account signs in, and says what is in the account.
	Account(ctx context.Context) (Account, error)

	// Check says of each name whether somebody can register it. There are MostNames at once.
	Check(ctx context.Context, names []string) ([]Found, error)
	// Endings says what each ending costs and needs, in the order of the names. One that the
	// registrar does not have says so in Cannot.
	Endings(ctx context.Context, names []string) ([]Ending, error)

	// Fits says whether somebody can be the holder of a domain of an ending, as far as that can be
	// known without asking anybody: before they pay. If not, it is ErrRefused, with the reason.
	Fits(h Holder, ending string) error
	// Register registers a domain for a year. The account pays for it.
	Register(ctx context.Context, o Order) (Domain, error)
	// Move brings a domain here that is with another registrar. It takes minutes or days.
	Move(ctx context.Context, o Order) (Domain, error)
	// Renew renews a domain for a year. Ends is what Look said of it before: if that is not so
	// any more, somebody renewed it, and the answer is ErrRenewed.
	Renew(ctx context.Context, name string, ends time.Time) error
	// Restore gets a domain back that ran out, for as long as that is possible. Early says that it is
	// in its first days, in which that costs a year and no more: then the registrar may not take
	// more. Its name servers and its keys can be other ones afterwards.
	Restore(ctx context.Context, name string, early bool) error
	// GiveBack ends a domain at once. The money for it is lost, as a rule.
	GiveBack(ctx context.Context, name string) error

	// Look says how a domain of the account is now. ErrGone if it is not there.
	Look(ctx context.Context, name string) (Domain, error)
	// List returns the domains of the account, a page at a time. The first page is 0. More says
	// that there is another one. What it does not say of a domain is in Look: see Domain.
	List(ctx context.Context, page int) (domains []Domain, more bool, err error)

	// SetNameServers says who answers for the domain. There are at least two.
	SetNameServers(ctx context.Context, name string, servers []string) error
	// SetKeys says with which keys its zone is signed. None takes those away that are there.
	SetKeys(ctx context.Context, name string, keys []Key) error
	// SetLock says whether the domain can be moved to another registrar.
	SetLock(ctx context.Context, name string, locked bool) error
	// HolderOf says whose it is. What the registrar does not say is empty, or not as Innkeeper would
	// take it from a form: many domains are older than these rules.
	HolderOf(ctx context.Context, name string) (Holder, error)
	// SetHolder says whose it is. If the holder has to confirm it, the registrar writes to them.
	SetHolder(ctx context.Context, name string, h Holder) error
	// Code returns the secret with which the domain can be moved to another registrar. It is
	// for its holder alone, and is kept nowhere.
	Code(ctx context.Context, name string) (string, error)
	// Remind has the registrar write to the holder again, who did not confirm who they are.
	Remind(ctx context.Context, d Domain) error
}

// MostNames is how many names Check takes at once.
const MostNames = 15

// Account is the host's account.
type Account struct {
	// ID is what the registrar knows it by, and Name whose it is. Name can be empty.
	ID, Name string
	// Balance is what can be spent, without what is set aside for orders that go on.
	Balance money.Amount
}

// Free says whether somebody can register a name.
type Free string

const (
	// IsFree means that it can be registered now.
	IsFree Free = "free"
	// IsTaken means that somebody has it, or that the registry keeps it back.
	IsTaken Free = "taken"
	// IsPremium means that it is free, and costs more than others of its ending.
	IsPremium Free = "premium"
	// IsUnknown means that the registry did not answer, or does not have such names.
	IsUnknown Free = "unknown"
)

// Found is what there is to a name.
type Found struct {
	Name string
	Free Free
}

// Question is something that an ending asks of a holder besides who and where they are.
type Question string

const (
	// AsksUSNexus is what ties the holder to the United States, and AsksUSPurpose for what the
	// domain is.
	AsksUSNexus   Question = "us_nexus"
	AsksUSPurpose Question = "us_purpose"
	// AsksEUCitizenship is the country in the EU, or in Iceland, Liechtenstein or Norway, of
	// which somebody is a citizen who lives elsewhere.
	AsksEUCitizenship Question = "eu_citizenship"
)

// Questions are all that Innkeeper knows how to ask.
func Questions() []Question { return []Question{AsksUSNexus, AsksUSPurpose, AsksEUCitizenship} }

// Ending is what comes after the name, such as com or co.uk, with what the registrar charges.
// A price that is nil is one that the registrar does not say.
type Ending struct {
	Name string
	// Cannot says in English why the ending cannot be sold. Empty if it can.
	Cannot string
	// The prices for a year, or for the shortest time that there is.
	Register, Renew, Move, Restore *money.Amount
	// RestoreEarly is what it costs in the first days after a domain ran out.
	RestoreEarly *money.Amount
	// EarlyDays is for how many days that holds, and RestoreDays for how many days more the
	// domain can be had back after them. Both are 0 if the registrar does not say.
	EarlyDays, RestoreDays int
	// Asks is what has to be asked of whoever wants such a domain.
	Asks []Question
	// Signs says that the registry takes the keys that Innkeeper makes.
	Signs bool
	// MovesByCode says that a domain moves with a secret code.
	MovesByCode bool
}

// Holder is whose a domain is. All of it goes to the registry.
type Holder struct {
	FirstName, LastName string
	// Firm is empty for a person.
	Firm string
	// Street is with the number of the house.
	Street, Postcode, City string
	// Region is a state or province, for countries that have them in their addresses.
	Region string
	// Country is of two letters.
	Country string
	Email   string
	// Phone is as +49 30 1234567, with a space after the code of the country.
	Phone string
	// Language is de or en: in which the registrar writes to them.
	Language string
	// Answers are to what the ending asks.
	Answers map[Question]string
}

// Order is a domain that somebody wants.
type Order struct {
	Name   string
	Holder Holder
	// NameServers answer for it. For some endings, they have to know the domain already.
	NameServers []string
	// Code is for moving a domain, and empty for registering one.
	Code string
}

// Key is a public key of DNSSEC, with what is made of it. Some registrars want one, and others
// the other.
type Key struct {
	Flags, Protocol, Algorithm int
	// PublicKey is in base64.
	PublicKey string
	// Tag is the number that the key is known by, and Digest its SHA-256 in hexadecimal.
	Tag    int
	Digest string
}

// State says how it is with a domain.
type State string

const (
	// StateActive means that it is registered, and works. Some registrars say so in the first days
	// after a domain ran out, too: then Domain.Ends is in the past.
	StateActive State = "active"
	// StateMoving means that it is being registered or moved here. See Domain.Waits.
	StateMoving State = "moving"
	// StateFailed means that it was not registered or moved. Domain.Why can say more.
	StateFailed State = "failed"
	// StateEnded means that it ran out or was given back.
	StateEnded State = "ended"
)

// Waiting is for whom a domain waits that is on its way.
type Waiting string

const (
	// WaitsNobody means that the registrar does not say, or that nobody has to do anything.
	WaitsNobody Waiting = ""
	// WaitsHolder means that the holder has to say yes to an email.
	WaitsHolder Waiting = "holder"
	// WaitsRegistry means that the registry or the old registrar has some days to answer.
	WaitsRegistry Waiting = "registry"
)

// Proof says whether the holder confirmed who they are.
type Proof string

const (
	// ProofUnknown means that nobody asks for it, or that the registrar does not say.
	ProofUnknown Proof = ""
	// ProofGiven means that they did.
	ProofGiven Proof = "given"
	// ProofOpen means that they have to, or the domain stops working.
	ProofOpen Proof = "open"
	// ProofLate means that they did not, and that the domain does not work because of it.
	ProofLate Proof = "late"
)

// Domain is a domain in the account. Of those in a list, Since, Waits, Why, NameServers, Proof
// and ProofBy can be missing.
type Domain struct {
	Name  string
	State State
	Waits Waiting
	// Why is what the registrar says about one that failed.
	Why string
	// Ends is until when the registrar has to be told that it goes on. That can be some days
	// before the registry's own day.
	Ends time.Time
	// Since is when it was registered. Zero if the registrar does not say.
	Since time.Time
	// RestoreBy is until when one that ended can be had back. Zero if the registrar does not say.
	RestoreBy time.Time
	// Locked says that it cannot be moved, and Lockable that this can be changed.
	Locked, Lockable bool
	// RenewsItself says that the registrar renews it on its own, whoever pays.
	RenewsItself bool
	NameServers  []string
	Proof        Proof
	// ProofBy is the last day for the proof.
	ProofBy time.Time
	// HolderEmail is where the registrar writes to for it.
	HolderEmail string
}

// Split takes a name apart into what comes before its ending and the ending, which is one of
// those given. The longest one counts: example.co.uk is of co.uk, and not of uk.
func Split(name string, endings []string) (label, ending string, ok bool) {
	for e := range slices.Values(endings) {
		before, found := strings.CutSuffix(name, "."+e)
		if found && before != "" && !strings.Contains(before, ".") && len(e) > len(ending) {
			label, ending, ok = before, e, true
		}
	}
	return label, ending, ok
}

// Cut takes a name apart at its first dot: all that a registrar has is right below its ending.
func Cut(name string) (label, ending string) {
	label, ending, _ = strings.Cut(name, ".")
	return label, ending
}
