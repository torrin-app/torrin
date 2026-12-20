package handlers

import (
	"testing"
	"time"

	"github.com/torrin-app/torrin/shared/auth"
)

func TestHasActiveRecurringSub(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	cases := []struct {
		name   string
		user   *auth.User
		period string
		want   bool
	}{
		{"active sub switching to yearly routes to portal", &auth.User{SubscriptionID: "sub_1", ExpiresAt: future}, "yearly", true},
		{"active sub switching to monthly routes to portal", &auth.User{SubscriptionID: "sub_1", ExpiresAt: future}, "monthly", true},
		{"no subscription can checkout fresh", &auth.User{SubscriptionID: "", ExpiresAt: future}, "yearly", false},
		{"expired sub can re-subscribe", &auth.User{SubscriptionID: "sub_1", ExpiresAt: past}, "yearly", false},
		{"lifetime purchase is not a recurring switch", &auth.User{SubscriptionID: "sub_1", ExpiresAt: future}, "lifetime", false},
	}
	for _, c := range cases {
		if got := hasActiveRecurringSub(c.user, c.period); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
