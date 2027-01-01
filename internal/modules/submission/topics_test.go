package submission

import "testing"

// The vendor portal's topic list (src/pages/dashboard/Support.tsx) must be
// accepted here, or every support request is rejected.
func TestVendorPortalSupportTopicsAreAccepted(t *testing.T) {
	for _, topic := range []string{
		"Account and sign-in", "Vendor onboarding and approval", "Store setup and permissions",
		"Orders and print jobs", "POS and receipts", "Inventory", "Subscriptions and payments",
		"Chat and notifications", "Technical problem", "Other",
	} {
		if !isSupportTopic(topic) {
			t.Errorf("topic %q is rejected", topic)
		}
	}
	if isSupportTopic("nonsense") {
		t.Error("unknown topic accepted")
	}
}
