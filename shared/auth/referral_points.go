package auth

import "context"

// ReferralPointsTarget is the weighted bar a partner clears to earn their reward.
const ReferralPointsTarget = 50

// tierWeight scales a referred sub by what its plan is worth. A Pro sub is a full
// point; cheaper tiers count proportionally so the bar reflects Pro-level value.
var tierWeight = map[string]float64{"pro": 1, "standard": 0.5, "starter": 0.25}

// clawbackMethods are the card rails whose points reverse on a refund/dispute.
// Crypto, wallet and reseller payments are final, so they never claw back.
var clawbackMethods = map[string]bool{"bachs": true, "gumroad": true, "card": true}

type PointsReport struct {
	Points float64        `json:"points"`
	Target int            `json:"target"`
	ByTier map[string]int `json:"by_tier"`
}

func TierWeight(planID string) float64 { return tierWeight[planID] }

// CreditReferralPoints records one weighted point for the referee's referrer,
// locked to the first plan they pay on (the primary key makes later sales a
// no-op). chargeRef ties a card sale to its charge so a later dispute can find
// it; it is empty for rails that never reverse.
func (s *Store) CreditReferralPoints(ctx context.Context, refereeID, planID, method, chargeRef string) {
	w := tierWeight[planID]
	if w == 0 {
		return
	}
	referrer := s.GetReferrerID(ctx, refereeID)
	if referrer == "" {
		return
	}
	s.pool.Exec(ctx, `
		INSERT INTO referral_points (referee_id, referrer_id, tier, weight, method, charge_ref)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (referee_id) DO NOTHING`,
		refereeID, referrer, planID, w, method, chargeRef)
}

// ClawbackReferralPointsByUser reverses a referee's card point when their account
// is disputed and we know the user (e.g. a gumroad dispute keyed by email).
func (s *Store) ClawbackReferralPointsByUser(ctx context.Context, refereeID string) {
	s.pool.Exec(ctx,
		`UPDATE referral_points SET refunded=TRUE WHERE referee_id=$1 AND method = ANY($2)`,
		refereeID, clawbackMethodList())
}

// ClawbackReferralPointsByCharge reverses the point tied to a disputed/refunded
// card charge (bachs refund/dispute events carry only the charge id).
func (s *Store) ClawbackReferralPointsByCharge(ctx context.Context, chargeRef string) {
	if chargeRef == "" {
		return
	}
	s.pool.Exec(ctx,
		`UPDATE referral_points SET refunded=TRUE WHERE charge_ref=$1 AND method = ANY($2)`,
		chargeRef, clawbackMethodList())
}

func clawbackMethodList() []string {
	out := make([]string, 0, len(clawbackMethods))
	for m := range clawbackMethods {
		out = append(out, m)
	}
	return out
}

// PartnerPoints totals a partner's live weighted points by referral code, minus
// any clawed-back card subs, broken down by tier.
func (s *Store) PartnerPoints(ctx context.Context, code string) PointsReport {
	rep := PointsReport{Target: ReferralPointsTarget, ByTier: map[string]int{}}
	rows, err := s.pool.Query(ctx, `
		SELECT rp.tier, COUNT(*), COALESCE(SUM(rp.weight),0)::float8
		FROM referral_points rp JOIN users u ON u.id = rp.referrer_id
		WHERE u.referral_code=$1 AND NOT rp.refunded
		GROUP BY rp.tier`, code)
	if err != nil {
		return rep
	}
	defer rows.Close()
	for rows.Next() {
		var tier string
		var count int
		var weight float64
		if rows.Scan(&tier, &count, &weight) == nil {
			rep.ByTier[tier] = count
			rep.Points += weight
		}
	}
	return rep
}
