package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/torrin-app/torrin/shared/plans"
)

func TestBachsCreateCheckout(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/checkout-sessions" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&got)
		json.NewEncoder(w).Encode(map[string]any{"checkout_id": "chk1", "checkout_url": "https://checkout.bachs.io/c/chk1", "status": "OPEN"})
	}))
	defer srv.Close()

	b := NewBachsHandler(srv.URL, "sk_sandbox_x", "whsec", "prod_1", "", "https://api.torrin.app", "https://torrin.app", "", nil)
	url, err := b.CreateCheckout(context.Background(), "a@b.com", "starter", "monthly", 0)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://checkout.bachs.io/c/chk1" {
		t.Errorf("checkout_url = %q", url)
	}
	if auth != "Bearer sk_sandbox_x" {
		t.Errorf("auth = %q", auth)
	}
	cart, _ := got["product_cart"].([]any)
	if len(cart) != 1 {
		t.Fatalf("product_cart = %v", got["product_cart"])
	}
	item := cart[0].(map[string]any)
	if item["product_id"] != "prod_1" || item["amount"] != "2.99" {
		t.Errorf("cart item = %v", item)
	}
	meta, _ := got["metadata"].(map[string]any)
	if meta["plan"] != "starter" || meta["period"] != "monthly" {
		t.Errorf("metadata = %v", meta)
	}
}

func TestBachsCreateSubscriptionCheckout(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		json.NewEncoder(w).Encode(map[string]any{"checkout_url": "https://checkout.bachs.io/c/sub1"})
	}))
	defer srv.Close()

	b := NewBachsHandler(srv.URL, "sk", "whsec", "prod_1", "standard-monthly:prod_sub", "", "https://torrin.app", "", nil)
	url, err := b.CreateCheckout(context.Background(), "a@b.com", "standard", "monthly", 0)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://checkout.bachs.io/c/sub1" {
		t.Errorf("checkout_url = %q", url)
	}
	item := got["product_cart"].([]any)[0].(map[string]any)
	if item["product_id"] != "prod_sub" {
		t.Errorf("recurring checkout should use the sub product, got %v", item)
	}
	if _, hasAmount := item["amount"]; hasAmount {
		t.Errorf("recurring checkout must not send an amount, got %v", item)
	}
}

func TestBachsBlackFridaySkipsSubscription(t *testing.T) {
	plans.BlackFridayActive = true
	defer func() { plans.BlackFridayActive = false }()

	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		json.NewEncoder(w).Encode(map[string]any{"checkout_url": "https://checkout.bachs.io/c/bf"})
	}))
	defer srv.Close()

	b := NewBachsHandler(srv.URL, "sk", "whsec", "prod_1", "standard-monthly:prod_sub", "", "https://torrin.app", "", nil)
	if _, err := b.CreateCheckout(context.Background(), "a@b.com", "standard", "monthly", 0); err != nil {
		t.Fatal(err)
	}
	item := got["product_cart"].([]any)[0].(map[string]any)
	if item["product_id"] != "prod_1" {
		t.Errorf("black friday monthly should use the one-time product, got %v", item)
	}
	if item["amount"] != "4.49" {
		t.Errorf("black friday monthly must send the discounted amount 4.49, got %v", item["amount"])
	}
}

func TestBachsCreateCheckoutUnknownPlan(t *testing.T) {
	b := NewBachsHandler("http://x", "sk", "whsec", "prod_1", "", "", "", "", nil)
	if _, err := b.CreateCheckout(context.Background(), "a@b.com", "nope", "monthly", 0); err == nil {
		t.Error("expected error for unknown plan")
	}
}

func signBachs(secret string, body string) (string, string) {
	ts := fmt.Sprintf("%d", time.Now().Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s.%s", ts, body)
	return ts, hex.EncodeToString(mac.Sum(nil))
}

func TestBachsWebhookBadSignature(t *testing.T) {
	b := NewBachsHandler("http://x", "sk", "whsec", "prod_1", "", "", "", "", nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/bachs", strings.NewReader(`{"id":"evt_1","type":"collection.succeeded"}`))
	req.Header.Set("X-Bachs-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	req.Header.Set("X-Bachs-Signature", "deadbeef")
	b.HandleWebhook(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestBachsWebhookPaymentLinkDonation(t *testing.T) {
	b := NewBachsHandler("http://x", "sk", "whsec", "prod_1", "", "", "", "", nil)
	body := `{"id":"evt_pl","type":"collection.succeeded","data":{"amount":"5.00","currency":"USD","customer":{"name":"donor@x.com"},"metadata":{"payment_link_id":"pl_x","from_payment_link":true}}}`
	ts, sig := signBachs("whsec", body)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/bachs", strings.NewReader(body))
	req.Header.Set("X-Bachs-Timestamp", ts)
	req.Header.Set("X-Bachs-Signature", sig)
	b.HandleWebhook(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (bool in metadata must not break parsing)", rec.Code)
	}
}

func TestBachsCheckoutEnabled(t *testing.T) {
	b := NewBachsHandler("http://x", "sk", "whsec", "prod_1", "", "", "", "", nil)
	defer func() { BachsCheckoutEnabled = true }()
	BachsCheckoutEnabled = false
	if b.CheckoutEnabled() {
		t.Error("checkout must be off when BachsCheckoutEnabled=false")
	}
	if !b.Enabled() {
		t.Error("the handler itself must stay enabled so portal + webhook keep working")
	}
	BachsCheckoutEnabled = true
	if !b.CheckoutEnabled() {
		t.Error("checkout must be on when enabled and configured")
	}
}

func TestBachsIsDonation(t *testing.T) {
	cases := []struct {
		name string
		meta map[string]string
		want bool
	}{
		{"topup is not a donation", map[string]string{"type": "topup", "credits": "2000"}, false},
		{"plan is not a donation", map[string]string{"plan": "pro", "period": "monthly"}, false},
		{"subscription cycle (no metadata) is not a donation", map[string]string{}, false},
		{"payment-link payment is a donation", map[string]string{"payment_link_id": "pl_x"}, true},
	}
	for _, c := range cases {
		if got := isDonation(c.meta); got != c.want {
			t.Errorf("%s: isDonation = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBachsWebhookIgnoresNonPaid(t *testing.T) {
	// users is nil: a non-paid event must return before any store access.
	b := NewBachsHandler("http://x", "sk", "whsec", "prod_1", "", "", "", "", nil)
	body := `{"id":"evt_2","type":"collection.abandoned","data":{}}`
	ts, sig := signBachs("whsec", body)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/bachs", strings.NewReader(body))
	req.Header.Set("X-Bachs-Timestamp", ts)
	req.Header.Set("X-Bachs-Signature", sig)
	b.HandleWebhook(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}
