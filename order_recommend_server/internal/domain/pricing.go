package domain

import "time"

// PricingModel — данные, которые нужны правилу «выгодный заказ».
// Реализация живёт в infrastructure/artifacts, домен её не знает.
type PricingModel interface {
	PriceRatioThreshold() float64
	PickupSeconds(pickupM int) float64
	// IdleSeconds зависит от даты: в бэктесте простой считается
	// leave-one-date-out, а не средним по всем дням.
	IdleSeconds(toZone string, at time.Time) float64
	RateThreshold(fromZone string, dow, slot int) float64
}

// Evaluation — результат проверки заказа по глобальному правилу.
type Evaluation struct {
	PriceRatio float64
	PriceOK    bool
	Rate       float64
	Threshold  float64
	Profitable bool
}

// Evaluate применяет глобальное правило: цена >= рекомендованной И rate >= p40.
// Личный порог водителя сюда не входит — его применяет usecase.
func Evaluate(o Order, pickupM int, at time.Time, model PricingModel) Evaluation {
	dow, slot := DowSlot(at)

	ratio := o.PriceRatio()
	priceOK := o.RecommendedPrice > 0 && ratio >= model.PriceRatioThreshold()

	pickupS := model.PickupSeconds(pickupM)
	// Простой после высадки зависит от времени суток. Ехать 40 минут
	// в 17:50 и искать следующий заказ в 18:30 — это уже другой слот,
	// поэтому idle считаем на момент прибытия, а не на момент оффера.
	arrival := ArrivalTime(o, pickupS, at)
	idleS := model.IdleSeconds(o.ToZone, arrival)
	denom := pickupS + float64(o.TripDurationS) + idleS

	rate := 0.0
	if denom > 0 {
		rate = 3600 * float64(o.PassengerPrice) / denom
	}

	threshold := model.RateThreshold(o.FromZone, dow, slot)

	return Evaluation{
		PriceRatio: ratio,
		PriceOK:    priceOK,
		Rate:       rate,
		Threshold:  threshold,
		Profitable: priceOK && rate >= threshold,
	}
}

// ArrivalTime — когда водитель примерно освободится после этой поездки.
func ArrivalTime(o Order, pickupS float64, at time.Time) time.Time {
	return at.Add(time.Duration((pickupS + float64(o.TripDurationS)) * float64(time.Second)))
}

// DowSlot переводит время в день недели (1..7) и 15-минутный слот (0..95).
func DowSlot(at time.Time) (dow, slot int) {
	dow = int(at.Weekday())
	if dow == 0 {
		dow = 7 // воскресенье в данных = 7
	}
	slot = at.Hour()*4 + at.Minute()/15
	return dow, slot
}
