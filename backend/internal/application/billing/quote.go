package billing

import (
	"context"
	"fmt"
	"math"
	"time"

	"katalog/backend/internal/application"
)

type PlanChoice struct {
	Plan, Period string
}

type Quote struct {
	Action, Kind, Plan, Period, FromPlan string
	AmountKopecks                        int64
	Days                                 int
	PeriodEnd                            time.Time
}

func planRank(plan string) int {
	for i, id := range planIDs {
		if id == plan {
			return i
		}
	}
	return -1
}

func (p PlanChoice) validate() error {
	if planRank(p.Plan) < 0 {
		return &application.Problem{Kind: application.Invalid, Code: "invalid_plan", Message: "plan must be one of: free, standard, pro, business"}
	}
	switch p.Period {
	case "", month, year:
		return nil
	default:
		return &application.Problem{Kind: application.Invalid, Code: "invalid_period", Message: "period must be month or year"}
	}
}

func trialActive() *application.Problem {
	return &application.Problem{Kind: application.Conflict, Code: "trial_active", Message: "paid checkout is available after the trial"}
}

func (s *Service) Quote(ctx context.Context, shop Shop, choice PlanChoice, options Options) (Quote, error) {
	_, q, err := s.quoteSelection(ctx, shop, choice, options)
	if err != nil {
		return Quote{}, err
	}
	if q.Action == "trial_active" {
		return Quote{}, trialActive()
	}
	return q, nil
}

func (s *Service) quoteSelection(ctx context.Context, shop Shop, choice PlanChoice, options Options) (*Subscription, Quote, error) {
	if err := choice.validate(); err != nil {
		return nil, Quote{}, err
	}
	sub, err := loadSubscription(ctx, s.Repository, shop.ID)
	if err != nil {
		return nil, Quote{}, fmt.Errorf("load subscription: %w", err)
	}
	q, err := quotePlan(ctx, s.Repository, shop, sub, choice.Plan, choice.Period == year, time.Now(), options)
	if err != nil {
		return nil, Quote{}, fmt.Errorf("quote plan: %w", err)
	}
	return sub, q, nil
}

// roundRub округляет копейки до целых рублей для доплаты по дням.
func roundRub(k int64) int64 { return (k + 50) / 100 * 100 }

func paidPeriodActive(shop Shop, sub *Subscription, now time.Time) bool {
	return sub != nil && sub.Status != expired && sub.PeriodEnd.After(now) && shop.Plan == sub.Plan
}

const firstStandardMonthKopecks = 1000

// quotePlan используется для предпросмотра и повторного расчёта под замком перед оплатой.
func quotePlan(ctx context.Context, repo quoteRepository, shop Shop, sub *Subscription, plan string, annual bool, now time.Time, options Options) (Quote, error) {
	period := month
	if annual {
		period = year
	}
	q := Quote{Plan: plan, Period: period}

	if !paidPeriodActive(shop, sub, now) {
		if plan == free {
			q.Action = "current"
			if shop.Plan != free {
				// Пробный период «Про» закончится сам.
				q.Action = "schedule"
				if shop.PaidUntil != nil {
					q.PeriodEnd = *shop.PaidUntil
				}
			}
			return q, nil
		}
		if shop.TrialEndsAt != nil && shop.TrialEndsAt.After(now) {
			q.Action = "trial_active"
			return q, nil
		}
		q.Action, q.Kind = "pay", "period"
		q.AmountKopecks = options.Price(plan, annual)
		if sub == nil && plan == standard && !annual && shop.ID.String() == options.FirstStandardMonthShopID {
			q.AmountKopecks = min(q.AmountKopecks, firstStandardMonthKopecks)
		}
		q.PeriodEnd = now.AddDate(0, 0, options.Days(annual))
		return q, nil
	}

	cur := sub.Plan
	curYear := sub.Period == year
	end := sub.PeriodEnd
	days := int(math.Ceil(end.Sub(now).Hours() / 24))
	q.FromPlan = cur
	switch {
	case planRank(plan) < planRank(cur) || (plan == cur && curYear && !annual):
		q.Action, q.PeriodEnd = "schedule", end
	case plan == cur && annual == curYear:
		q.Action, q.PeriodEnd = "current", end
	case !curYear && annual:
		// Годовой период начинается сразу, оставшиеся дни месяца засчитываются.
		creditPrice := options.Price(cur, false)
		discounted, err := repo.HasDiscountedFirstMonth(ctx, shop.ID, sub.PeriodStart, sub.PeriodEnd, firstStandardMonthKopecks)
		if err != nil {
			return Quote{}, fmt.Errorf("check first month price: %w", err)
		}
		if discounted {
			creditPrice -= max(0, options.Price(standard, false)-firstStandardMonthKopecks)
		}
		credit := creditPrice * int64(days) / int64(options.Days(false))
		q.Action, q.Kind, q.Days = "pay", "switch", days
		q.AmountKopecks = roundRub(options.Price(plan, true) - credit)
		q.PeriodEnd = now.AddDate(0, 0, options.Days(true))
	default:
		// Выше в том же периоде доплачивается разница до конца периода.
		q.Period = sub.Period
		diff := options.Price(plan, curYear) - options.Price(cur, curYear)
		q.Action, q.Kind, q.Days = "pay", "upgrade", days
		q.AmountKopecks = roundRub(diff * int64(days) / int64(options.Days(curYear)))
		q.PeriodEnd = end
	}
	if q.Action == "pay" && q.AmountKopecks < 100 {
		q.AmountKopecks = 100 // ЮKassa не принимает нулевой платёж
	}
	return q, nil
}
