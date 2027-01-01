// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"fmt"
	"net/mail"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
)

// FieldError is an answer that is not valid. Path names the field as in the
// unattended file, such as identity.hostname; Message is for people.
type FieldError struct {
	Path    string
	Message string
}

func (e *FieldError) Error() string { return e.Path + ": " + e.Message }

// ForPeople returns the message with the field's name as the wizard shows
// it, such as "Panel domain: enter a full host name, …".
func (e *FieldError) ForPeople() string {
	if l, ok := labels[e.Path]; ok {
		return l + ": " + e.Message
	}
	return e.Message
}

// labels are the wizard's names for the fields.
var labels = map[string]string{
	"language":                     "Language",
	"purpose":                      "Purpose",
	"hosting_model":                "Hosting model",
	"roles":                        "Roles",
	"done":                         "Steps",
	"step":                         "Step",
	"identity.hostname":            "Host name",
	"identity.public_ipv4":         "Public IPv4 address",
	"identity.public_ipv6":         "Public IPv6 address",
	"identity.nameservers":         "Nameservers",
	"identity.nameserver_names":    "Nameservers",
	"identity.acme_email":          "Contact email for certificates",
	"backups.target":               "Backups",
	"backups.local_path":           "Backup directory",
	"backups.s3.endpoint":          "Endpoint",
	"backups.s3.region":            "Region",
	"backups.s3.bucket":            "Bucket",
	"backups.s3.access_key_id":     "Access key ID",
	"backups.remote.host":          "Remote host",
	"backups.remote.port":          "Port",
	"backups.remote.user":          "Remote user",
	"backups.remote.path":          "Remote path",
	"backups.keep.days":            "Keep every backup",
	"backups.keep.weeks":           "Then one a week",
	"backups.keep.months":          "Then one a month",
	"business.legal_name":          "Legal name",
	"business.address":             "Address",
	"business.country":             "Country",
	"business.tax_id":              "Tax number",
	"business.currency":            "Currency",
	"business.tax_regime":          "Tax regime",
	"business.invoice_prefix":      "Invoice prefix",
	"business.invoice_next_number": "Next invoice number",
	"business.storefront_domain":   "Storefront domain",
	"business.brand_color":         "Brand colour",
	"ai.provider":                  "AI provider",
	"ai.base_url":                  "Base URL",
	"s3_secret_key":                "Secret key",
	"ai_key":                       "API key",
	"email.host":                   "Relay",
	"email.port":                   "Port",
	"email.sender":                 "Sender",
	"email.user":                   "User name",
	"email.projects":               "Mail of the projects",
	"email.spf":                    "What SPF needs",
	"smtp_password":                "Password",
	"watchdog_url":                 "Watchdog",
}

func fieldError(path, format string, args ...any) *FieldError {
	return &FieldError{Path: path, Message: fmt.Sprintf(format, args...)}
}

// Limits on answers, so that the stored document stays small.
const (
	maxText       = 200
	maxAddress    = 500
	maxPath       = 1024
	maxURL        = 2048
	maxSecret     = 4096
	maxNameserver = 13
	maxEmail      = 254
)

var (
	hostLabel    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	linuxUser    = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	s3Region     = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	s3Bucket     = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	accessKeyID  = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)
	countryCode  = regexp.MustCompile(`^[A-Z]{2}$`)
	currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)
	taxID        = regexp.MustCompile(`^[A-Z0-9][A-Z0-9 .-]{0,49}$`)
	prefix       = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,20}$`)
	colour       = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// euCountries are the member states of the European Union, for EU VAT.
var euCountries = []string{
	"AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "ES", "FI", "FR", "GR", "HR", "HU",
	"IE", "IT", "LT", "LU", "LV", "MT", "NL", "PL", "PT", "RO", "SE", "SI", "SK",
}

// clean checks the format of every answer that is given and returns them
// tidied: spaces trimmed, host names in lower case, the control role added,
// and the roles and done steps without repeats, in order. Answers may be
// incomplete; issues says what is missing.
func clean(in *setupv1.SetupAnswers) (*setupv1.SetupAnswers, error) {
	a := &setupv1.SetupAnswers{}
	if in != nil {
		a = proto.CloneOf(in)
	}
	switch a.Language = strings.TrimSpace(a.GetLanguage()); a.GetLanguage() {
	case "":
		a.Language = "en"
	case "en":
	default:
		return nil, fieldError("language", "only English (en) is available for now")
	}
	if err := checkEnum("purpose", a.GetPurpose()); err != nil {
		return nil, err
	}
	if err := checkEnum("hosting_model", a.GetHostingModel()); err != nil {
		return nil, err
	}

	roles, err := cleanRoles(a.GetRoles())
	if err != nil {
		return nil, err
	}
	a.Roles = roles

	done := make([]setupv1.SetupStep, 0, len(a.GetDone()))
	for _, s := range a.GetDone() {
		if s == setupv1.SetupStep_SETUP_STEP_UNSPECIFIED || checkEnum("done", s) != nil {
			return nil, fieldError("done", "unknown step %v", s)
		}
		done = append(done, s)
	}
	slices.Sort(done)
	a.Done = slices.Compact(done)

	if a.Identity, err = cleanIdentity(a.GetIdentity()); err != nil {
		return nil, err
	}
	if a.Backups, err = cleanBackups(a.GetBackups()); err != nil {
		return nil, err
	}
	if a.Business, err = cleanBusiness(a.GetBusiness()); err != nil {
		return nil, err
	}
	if a.Ai, err = cleanAI(a.GetAi()); err != nil {
		return nil, err
	}
	if a.Email, err = cleanEmail(a.GetEmail()); err != nil {
		return nil, err
	}
	if a.WatchdogUrl, err = cleanWatchdog(a.GetWatchdogUrl()); err != nil {
		return nil, err
	}
	return a, nil
}

// cleanRoles checks roles and adds the control role, which this server
// always keeps. No roles means no answer: the server keeps the roles it
// joined with.
func cleanRoles(rs []nodev1.NodeRole) ([]nodev1.NodeRole, error) {
	if len(rs) == 0 {
		return nil, nil
	}
	ids, err := nodes.RoleIDsOf(append([]nodev1.NodeRole{nodev1.NodeRole_NODE_ROLE_CONTROL}, rs...))
	if err != nil {
		return nil, fieldError("roles", "%v", err)
	}
	return nodes.RoleEnums(ids), nil
}

func cleanIdentity(in *setupv1.ServerIdentity) (*setupv1.ServerIdentity, error) {
	id := &setupv1.ServerIdentity{}
	if in != nil {
		id = proto.CloneOf(in)
	}
	var err error
	if id.Hostname, err = hostName("identity.hostname", id.GetHostname()); err != nil {
		return nil, err
	}
	if id.PublicIpv4, err = address("identity.public_ipv4", id.GetPublicIpv4(), true); err != nil {
		return nil, err
	}
	if id.PublicIpv6, err = address("identity.public_ipv6", id.GetPublicIpv6(), false); err != nil {
		return nil, err
	}
	// The installer's to set, not an answer.
	id.PanelDomain = ""
	if err := checkEnum("identity.nameservers", id.GetNameservers()); err != nil {
		return nil, err
	}
	var names []string
	if id.GetNameservers() == setupv1.Nameservers_NAMESERVERS_OWN {
		for _, raw := range id.GetNameserverNames() {
			n, err := hostName("identity.nameserver_names", raw)
			if err != nil {
				return nil, err
			}
			if n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		if len(names) > maxNameserver {
			return nil, fieldError("identity.nameserver_names", "enter at most %d nameservers", maxNameserver)
		}
	}
	id.NameserverNames = names
	if id.AcmeEmail, err = emailAddress("identity.acme_email", id.GetAcmeEmail()); err != nil {
		return nil, err
	}
	return id, nil
}

func cleanBackups(in *setupv1.Backups) (*setupv1.Backups, error) {
	b := &setupv1.Backups{}
	if in != nil {
		b = proto.CloneOf(in)
	}
	if err := checkEnum("backups.target", b.GetTarget()); err != nil {
		return nil, err
	}
	var err error
	if b.LocalPath, err = absPath("backups.local_path", b.GetLocalPath()); err != nil {
		return nil, err
	}
	if s3 := b.GetS3(); s3 != nil {
		if s3.Endpoint, err = webURL("backups.s3.endpoint", s3.GetEndpoint(), false); err != nil {
			return nil, err
		}
		if s3.Region = strings.TrimSpace(s3.GetRegion()); s3.GetRegion() != "" && !s3Region.MatchString(s3.GetRegion()) {
			return nil, fieldError("backups.s3.region", "enter a region such as eu-central-1")
		}
		if s3.Bucket = strings.TrimSpace(s3.GetBucket()); s3.GetBucket() != "" && !s3Bucket.MatchString(s3.GetBucket()) {
			return nil, fieldError("backups.s3.bucket", "enter a bucket name of 3 to 63 lower-case letters, digits, dots and hyphens")
		}
		s3.AccessKeyId = strings.TrimSpace(s3.GetAccessKeyId())
		if s3.GetAccessKeyId() != "" && !accessKeyID.MatchString(s3.GetAccessKeyId()) {
			return nil, fieldError("backups.s3.access_key_id", "enter the access key ID without spaces")
		}
	}
	if r := b.GetRemote(); r != nil {
		if r.Host, err = hostOrAddress("backups.remote.host", r.GetHost()); err != nil {
			return nil, err
		}
		if r.GetPort() > 65535 {
			return nil, fieldError("backups.remote.port", "enter a port from 1 to 65535")
		}
		if r.User = strings.TrimSpace(r.GetUser()); r.GetUser() != "" && !linuxUser.MatchString(r.GetUser()) {
			return nil, fieldError("backups.remote.user", "enter a user name such as backup")
		}
		if r.Path, err = absPath("backups.remote.path", r.GetPath()); err != nil {
			return nil, err
		}
	}
	return b, cleanKeep(b)
}

// cleanKeep checks how long backups are kept. Without days nothing is said, and
// the defaults apply.
func cleanKeep(b *setupv1.Backups) error {
	k := b.GetKeep()
	switch {
	case k.GetDays() == 0 && k.GetWeeks() == 0 && k.GetMonths() == 0:
		b.Keep = nil
	case k.GetDays() < 1 || k.GetDays() > 366:
		return fieldError("backups.keep.days", "enter a number of days from 1 to 366")
	case k.GetWeeks() > 260:
		return fieldError("backups.keep.weeks", "enter a number of weeks up to 260")
	case k.GetMonths() > 120:
		return fieldError("backups.keep.months", "enter a number of months up to 120")
	}
	return nil
}

func cleanBusiness(in *setupv1.Business) (*setupv1.Business, error) {
	b := &setupv1.Business{}
	if in != nil {
		b = proto.CloneOf(in)
	}
	var err error
	if b.LegalName, err = text("business.legal_name", b.GetLegalName(), maxText, false); err != nil {
		return nil, err
	}
	if b.Address, err = text("business.address", b.GetAddress(), maxAddress, true); err != nil {
		return nil, err
	}
	if b.Country = strings.ToUpper(strings.TrimSpace(b.GetCountry())); b.GetCountry() != "" && !countryCode.MatchString(b.GetCountry()) {
		return nil, fieldError("business.country", "enter a two-letter country code, such as FR")
	}
	if b.TaxId = strings.ToUpper(strings.TrimSpace(b.GetTaxId())); b.GetTaxId() != "" && !taxID.MatchString(b.GetTaxId()) {
		return nil, fieldError("business.tax_id", "enter the tax number with letters, digits, spaces, dots and hyphens only")
	}
	if b.Currency = strings.ToUpper(strings.TrimSpace(b.GetCurrency())); b.GetCurrency() != "" && !currencyCode.MatchString(b.GetCurrency()) {
		return nil, fieldError("business.currency", "enter a three-letter currency code, such as EUR")
	}
	if err := checkEnum("business.tax_regime", b.GetTaxRegime()); err != nil {
		return nil, err
	}
	if b.InvoicePrefix = strings.TrimSpace(b.GetInvoicePrefix()); !prefix.MatchString(b.GetInvoicePrefix()) {
		return nil, fieldError("business.invoice_prefix", "use at most 20 letters, digits, dots, slashes, hyphens and underscores")
	}
	if b.GetInvoiceNextNumber() > 1_000_000_000_000 {
		return nil, fieldError("business.invoice_next_number", "enter a number up to 1,000,000,000,000")
	}
	if b.StorefrontDomain, err = hostName("business.storefront_domain", b.GetStorefrontDomain()); err != nil {
		return nil, err
	}
	if b.BrandColor = strings.ToLower(strings.TrimSpace(b.GetBrandColor())); b.GetBrandColor() != "" && !colour.MatchString(b.GetBrandColor()) {
		return nil, fieldError("business.brand_color", "enter a colour as #rrggbb, such as #7a1f3d")
	}
	return b, nil
}

func cleanAI(in *setupv1.AISettings) (*setupv1.AISettings, error) {
	ai := &setupv1.AISettings{}
	if in != nil {
		ai = proto.CloneOf(in)
	}
	if err := checkEnum("ai.provider", ai.GetProvider()); err != nil {
		return nil, err
	}
	var err error
	if ai.BaseUrl, err = webURL("ai.base_url", ai.GetBaseUrl(), true); err != nil {
		return nil, err
	}
	if u, err := url.Parse(ai.GetBaseUrl()); err == nil && u.Scheme == "http" {
		if a, err := netip.ParseAddr(u.Hostname()); err == nil && !a.Unmap().IsPrivate() && !a.Unmap().IsLoopback() && !a.Unmap().IsLinkLocalUnicast() {
			return nil, fieldError("ai.base_url", "without https, only a machine of your own with a private address can be asked")
		}
	}
	return ai, nil
}

// cleanSecret checks a secret to store. Empty means remove it.
func cleanSecret(p, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) > maxSecret || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", fieldError(p, "enter the key on one line, at most %d characters", maxSecret)
	}
	return s, nil
}

func checkEnum(p string, e protoreflect.Enum) error {
	if e.Descriptor().Values().ByNumber(e.Number()) == nil {
		return fieldError(p, "unknown value %d", e.Number())
	}
	return nil
}

// hostName checks a fully qualified host name such as host1.example.com.
func hostName(p, raw string) (string, error) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if h == "" {
		return "", nil
	}
	labels := strings.Split(h, ".")
	ok := len(h) <= 253 && len(labels) >= 2 &&
		strings.Trim(labels[len(labels)-1], "0123456789") != "" // not an IPv4 address
	for _, l := range labels {
		ok = ok && hostLabel.MatchString(l)
	}
	if !ok {
		return "", fieldError(p, "enter a full host name, such as host1.example.com")
	}
	return h, nil
}

// address checks a public address of the server.
func address(p, raw string, v4 bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	ip, err := netip.ParseAddr(s)
	if err != nil || ip.Zone() != "" || ip.Is4In6() || ip.Is4() != v4 || !ip.IsGlobalUnicast() {
		if v4 {
			return "", fieldError(p, "enter an IPv4 address, such as 203.0.113.10")
		}
		return "", fieldError(p, "enter an IPv6 address, such as 2001:db8::10")
	}
	return ip.String(), nil
}

func hostOrAddress(p, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if ip, err := netip.ParseAddr(s); err == nil && ip.Zone() == "" {
		return ip.String(), nil
	}
	h, err := hostName(p, s)
	if err != nil {
		return "", fieldError(p, "enter a host name or an IP address")
	}
	return h, nil
}

func emailAddress(p, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" || len(s) > maxEmail {
		return "", fieldError(p, "enter an email address, such as admin@example.com")
	}
	return s, nil
}

// absPath checks an absolute path other than the root directory.
func absPath(p, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !strings.HasPrefix(s, "/") || s == "/" || path.Clean(s) != s || len(s) > maxPath ||
		strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", fieldError(p, "enter an absolute path, such as /var/backups/innkeeper")
	}
	return s, nil
}

// webURL checks an https URL, or an http one too if allowHTTP.
func webURL(p, raw string, allowHTTP bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	ok := err == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && len(s) <= maxURL &&
		(u.Scheme == "https" || (allowHTTP && u.Scheme == "http"))
	if !ok {
		if allowHTTP {
			return "", fieldError(p, "enter a URL such as https://api.example.com/v1")
		}
		return "", fieldError(p, "enter an https URL, such as https://s3.eu-central-1.amazonaws.com")
	}
	return strings.TrimSuffix(s, "/"), nil
}

// text checks free text: no control characters except new lines when
// multiline.
func text(p, raw string, limit int, multiline bool) (string, error) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	bad := func(r rune) bool { return unicode.IsControl(r) && (!multiline || r != '\n') }
	if utf8.RuneCountInString(s) > limit || !utf8.ValidString(s) || strings.IndexFunc(s, bad) >= 0 {
		return "", fieldError(p, "use at most %d characters", limit)
	}
	return s, nil
}

// issues lists what the answers still need before setup can finish, by
// step. set says which secrets are stored.
func issues(a *setupv1.SetupAnswers, set *setupv1.SecretsSet) []*setupv1.SetupIssue {
	var out []*setupv1.SetupIssue
	add := func(step setupv1.SetupStep, msg string) {
		out = append(out, &setupv1.SetupIssue{Step: step, Message: msg})
	}
	if a.GetPurpose() == setupv1.Purpose_PURPOSE_UNSPECIFIED {
		add(setupv1.SetupStep_SETUP_STEP_PURPOSE, "Choose what you are installing Innkeeper for.")
	}
	if a.GetHostingModel() == setupv1.HostingModel_HOSTING_MODEL_UNSPECIFIED {
		add(setupv1.SetupStep_SETUP_STEP_HOSTING_MODEL, "Choose how you will host.")
	}

	id := a.GetIdentity()
	const identity = setupv1.SetupStep_SETUP_STEP_IDENTITY
	if id.GetPublicIpv4() == "" && id.GetPublicIpv6() == "" {
		add(identity, "Enter at least one public address.")
	}
	switch id.GetNameservers() {
	case setupv1.Nameservers_NAMESERVERS_UNSPECIFIED:
		add(identity, "Choose who serves DNS.")
	case setupv1.Nameservers_NAMESERVERS_OWN:
		if len(id.GetNameserverNames()) < 2 {
			add(identity, "Enter at least two nameservers.")
		}
	}

	b := a.GetBackups()
	const backups = setupv1.SetupStep_SETUP_STEP_BACKUPS
	switch b.GetTarget() {
	case setupv1.BackupTarget_BACKUP_TARGET_UNSPECIFIED:
		add(backups, "Choose where backups go, or no backups for now.")
	case setupv1.BackupTarget_BACKUP_TARGET_LOCAL:
		if b.GetLocalPath() == "" {
			add(backups, "Enter the backup directory.")
		}
	case setupv1.BackupTarget_BACKUP_TARGET_S3:
		s3 := b.GetS3()
		if s3.GetEndpoint() == "" || s3.GetBucket() == "" || s3.GetAccessKeyId() == "" {
			add(backups, "Enter the bucket's endpoint, name and access key ID.")
		}
		if !set.GetS3SecretKey() {
			add(backups, "Enter the bucket's secret key.")
		}
	case setupv1.BackupTarget_BACKUP_TARGET_REMOTE:
		add(backups, "Backups to another server over SSH are not offered. Choose a directory or a bucket, or no backups for now.")
	}

	if biz := a.GetBusiness(); commercial(a) && !unsaid(biz) {
		const business = setupv1.SetupStep_SETUP_STEP_BUSINESS
		if biz.GetLegalName() == "" || biz.GetAddress() == "" || biz.GetCountry() == "" {
			add(business, "Enter the business's legal name, address and country.")
		}
		if biz.GetCurrency() == "" {
			add(business, "Choose the currency.")
		}
		switch biz.GetTaxRegime() {
		case setupv1.TaxRegime_TAX_REGIME_UNSPECIFIED:
			add(business, "Choose the tax regime.")
		case setupv1.TaxRegime_TAX_REGIME_EU_VAT:
			if biz.GetCountry() != "" && !slices.Contains(euCountries, biz.GetCountry()) {
				add(business, "EU VAT needs a business in an EU member state.")
			}
		}
	}

	// AI is asked for in the settings only (ADR-0085). Without a key, or an address, nobody can ask it,
	// and the page says so.
	return out
}

// unsaid reports whether nobody has said yet who sells. That can wait: it is under Seller and taxes,
// too, and nothing is sold before it is said.
func unsaid(b *setupv1.Business) bool {
	return b.GetLegalName() == "" && b.GetAddress() == "" && b.GetCountry() == "" && b.GetCurrency() == "" &&
		b.GetTaxRegime() == setupv1.TaxRegime_TAX_REGIME_UNSPECIFIED
}

// stepsOf returns the steps the answers ask, in order: the business step
// only for a commercial service.
func stepsOf(a *setupv1.SetupAnswers) []setupv1.SetupStep {
	var out []setupv1.SetupStep
	for n := range setupv1.SetupStep_name {
		s := setupv1.SetupStep(n)
		if s == setupv1.SetupStep_SETUP_STEP_UNSPECIFIED || (s == setupv1.SetupStep_SETUP_STEP_BUSINESS && !commercial(a)) {
			continue
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// completeSteps returns the steps whose answers are complete, in order.
func completeSteps(a *setupv1.SetupAnswers, set *setupv1.SecretsSet) []setupv1.SetupStep {
	open := map[setupv1.SetupStep]bool{}
	for _, i := range issues(a, set) {
		open[i.GetStep()] = true
	}
	// Who sells can wait, but nobody has been asked for it yet.
	open[setupv1.SetupStep_SETUP_STEP_BUSINESS] = open[setupv1.SetupStep_SETUP_STEP_BUSINESS] || unsaid(a.GetBusiness())
	var out []setupv1.SetupStep
	for _, s := range stepsOf(a) {
		if !open[s] {
			out = append(out, s)
		}
	}
	return out
}
