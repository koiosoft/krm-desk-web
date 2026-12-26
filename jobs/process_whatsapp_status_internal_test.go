package jobs

import (
	"testing"

	"app/models"
)

// TestShouldApplyWhatsAppStatus guards the monotonic status decision logic,
// including the repeated-failed guard on an already failed delivery_status.
func TestShouldApplyWhatsAppStatus(t *testing.T) {
	cases := []struct {
		name                  string
		currentWAStatus       string
		currentDeliveryStatus string
		incomingStatus        string
		want                  bool
	}{
		// Repeated failed must not reapply an already failed delivery state,
		// even when the whatsapp_status metadata is absent or lagging.
		{"failed repeat with failed delivery and empty wa status", "", models.MessageDeliveryStatusFailed, "failed", false},
		{"failed repeat with failed delivery and sent wa status", "sent", models.MessageDeliveryStatusFailed, "failed", false},
		{"failed repeat with failed delivery and failed wa status", "failed", models.MessageDeliveryStatusFailed, "failed", false},
		{"failed repeat with failed delivery and delivered wa status", "delivered", models.MessageDeliveryStatusFailed, "failed", false},

		// Existing failed protections remain intact.
		{"failed blocked by failed wa status", "failed", models.MessageDeliveryStatusSent, "failed", false},
		{"failed blocked after delivered", "delivered", models.MessageDeliveryStatusSent, "failed", false},
		{"failed blocked after read", "read", models.MessageDeliveryStatusSent, "failed", false},
		{"failed applies to pending with empty wa status", "", models.MessageDeliveryStatusPending, "failed", true},
		{"failed applies to processing with sent wa status", "sent", models.MessageDeliveryStatusProcessing, "failed", true},
		{"failed applies to sent delivery with sent wa status", "sent", models.MessageDeliveryStatusSent, "failed", true},

		// Monotonic sent < delivered < read progression.
		{"sent applies to empty", "", models.MessageDeliveryStatusPending, "sent", true},
		{"sent duplicate ignored", "sent", models.MessageDeliveryStatusSent, "sent", false},
		{"sent after delivered ignored", "delivered", models.MessageDeliveryStatusSent, "sent", false},
		{"sent after read ignored", "read", models.MessageDeliveryStatusSent, "sent", false},
		{"delivered applies to empty", "", models.MessageDeliveryStatusPending, "delivered", true},
		{"delivered applies after sent", "sent", models.MessageDeliveryStatusSent, "delivered", true},
		{"delivered duplicate ignored", "delivered", models.MessageDeliveryStatusSent, "delivered", false},
		{"delivered after read ignored", "read", models.MessageDeliveryStatusSent, "delivered", false},
		{"read applies to empty", "", models.MessageDeliveryStatusPending, "read", true},
		{"read applies after sent", "sent", models.MessageDeliveryStatusSent, "read", true},
		{"read applies after delivered", "delivered", models.MessageDeliveryStatusSent, "read", true},
		{"read duplicate ignored", "read", models.MessageDeliveryStatusSent, "read", false},

		// Terminal failed state blocks any later progression, whether the
		// failure is recorded in metadata or only in delivery_status.
		{"sent blocked by failed wa status", "failed", models.MessageDeliveryStatusSent, "sent", false},
		{"delivered blocked by failed wa status", "failed", models.MessageDeliveryStatusSent, "delivered", false},
		{"read blocked by failed wa status", "failed", models.MessageDeliveryStatusSent, "read", false},
		{"sent blocked by failed delivery", "", models.MessageDeliveryStatusFailed, "sent", false},
		{"delivered blocked by failed delivery", "", models.MessageDeliveryStatusFailed, "delivered", false},
		{"read blocked by failed delivery", "", models.MessageDeliveryStatusFailed, "read", false},
		{"delivered blocked by failed delivery with sent wa status", "sent", models.MessageDeliveryStatusFailed, "delivered", false},

		// Unknown statuses never apply.
		{"unknown status never applies", "", models.MessageDeliveryStatusPending, "bogus", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shouldApplyWhatsAppStatus(tc.currentWAStatus, tc.currentDeliveryStatus, tc.incomingStatus)
			if got != tc.want {
				t.Fatalf("shouldApplyWhatsAppStatus(%q, %q, %q) = %v, want %v",
					tc.currentWAStatus, tc.currentDeliveryStatus, tc.incomingStatus, got, tc.want)
			}
		})
	}
}
