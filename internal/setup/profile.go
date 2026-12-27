// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"slices"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

// Features that a profile turns on (plan §3.3). The console hides the
// sections of a feature that is off.
const (
	// FeatureCommerce is the storefront, checkout, invoices and dunning.
	FeatureCommerce = "commerce"
	// FeatureSupport is the support desk.
	FeatureSupport = "support"
	// FeatureCustomers is customer logins to the Customer panel.
	FeatureCustomers = "customers"
	// FeatureMultiServer is more than one server, with decoupled roles.
	FeatureMultiServer = "multi_server"
	// FeatureResellers is resellers and white-label.
	FeatureResellers = "resellers"
)

// profiles maps each profile to its name in the database and its features.
var profiles = []struct {
	profile  setupv1.Profile
	id       string
	purpose  setupv1.Purpose
	model    setupv1.HostingModel
	features []string
}{
	{
		setupv1.Profile_PROFILE_PERSONAL_SERVER, ProfilePersonalServer,
		setupv1.Purpose_PURPOSE_OWN, setupv1.HostingModel_HOSTING_MODEL_SINGLE,
		[]string{},
	},
	{
		setupv1.Profile_PROFILE_PERSONAL_SHARED, "personal_shared",
		setupv1.Purpose_PURPOSE_OWN, setupv1.HostingModel_HOSTING_MODEL_SHARED,
		[]string{FeatureSupport, FeatureCustomers, FeatureMultiServer},
	},
	{
		setupv1.Profile_PROFILE_COMMERCIAL_SINGLE, "commercial_single",
		setupv1.Purpose_PURPOSE_COMMERCIAL, setupv1.HostingModel_HOSTING_MODEL_SINGLE,
		[]string{FeatureCommerce, FeatureSupport, FeatureCustomers, FeatureResellers},
	},
	{
		setupv1.Profile_PROFILE_COMMERCIAL_SHARED, "commercial_shared",
		setupv1.Purpose_PURPOSE_COMMERCIAL, setupv1.HostingModel_HOSTING_MODEL_SHARED,
		[]string{FeatureCommerce, FeatureSupport, FeatureCustomers, FeatureMultiServer, FeatureResellers},
	},
}

// ProfileOf returns the profile that a purpose and a hosting model give, or
// PROFILE_UNSPECIFIED while either is unset.
func ProfileOf(purpose setupv1.Purpose, model setupv1.HostingModel) setupv1.Profile {
	for _, p := range profiles {
		if p.purpose == purpose && p.model == model {
			return p.profile
		}
	}
	return setupv1.Profile_PROFILE_UNSPECIFIED
}

// Features returns the features that p turns on.
func Features(p setupv1.Profile) []string {
	for _, q := range profiles {
		if q.profile == p {
			return append([]string{}, q.features...)
		}
	}
	return []string{}
}

// Has reports whether a profile, by its name in the database, turns a feature on.
func Has(profile, feature string) bool {
	return slices.Contains(Features(parseProfile(profile)), feature)
}

// profileID returns p's name in the database; "" for no profile.
func profileID(p setupv1.Profile) string {
	for _, q := range profiles {
		if q.profile == p {
			return q.id
		}
	}
	return ""
}

// parseProfile reads a profile's name in the database.
func parseProfile(id string) setupv1.Profile {
	for _, q := range profiles {
		if q.id == id {
			return q.profile
		}
	}
	return setupv1.Profile_PROFILE_UNSPECIFIED
}

// profileName is how people read p.
func profileName(p setupv1.Profile) string {
	switch p {
	case setupv1.Profile_PROFILE_PERSONAL_SERVER:
		return "Personal server"
	case setupv1.Profile_PROFILE_PERSONAL_SHARED:
		return "Personal shared"
	case setupv1.Profile_PROFILE_COMMERCIAL_SINGLE:
		return "Commercial single server"
	case setupv1.Profile_PROFILE_COMMERCIAL_SHARED:
		return "Commercial shared"
	default:
		return "None"
	}
}

// commercial reports whether the answers are for a commercial hosting
// service, which needs the business step.
func commercial(a *setupv1.SetupAnswers) bool {
	return a.GetPurpose() == setupv1.Purpose_PURPOSE_COMMERCIAL
}
