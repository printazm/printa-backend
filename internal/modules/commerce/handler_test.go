package commerce

import "testing"

func TestCaseWorkflow(t *testing.T) {
	for _, tc := range []struct {
		status, kind, action string
		admin                bool
		want                 string
	}{
		{"OPEN", "DISPUTE", "COMMENT", false, "OPEN"},
		{"OPEN", "DISPUTE", "RESOLVED", false, ""},
		{"OPEN", "DISPUTE", "RESOLVED", true, "RESOLVED"},
		{"OPEN", "REFUND", "APPROVED", false, ""},
		{"OPEN", "REFUND", "REFUNDED", true, ""},
		{"OPEN", "REFUND", "APPROVED", true, "APPROVED"},
		{"APPROVED", "REFUND", "REFUNDED", false, ""},
		{"APPROVED", "REFUND", "REFUNDED", true, "REFUNDED"},
		{"REFUNDED", "REFUND", "REFUNDED", true, ""},
		{"REJECTED", "REFUND", "APPROVED", true, ""},
		{"RESOLVED", "DISPUTE", "COMMENT", true, ""},
	} {
		if got := next(tc.status, tc.kind, tc.action, tc.admin); got != tc.want {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}
