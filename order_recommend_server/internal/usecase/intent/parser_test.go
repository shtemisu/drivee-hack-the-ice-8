package intent

import "testing"

func TestParse(t *testing.T) {
	tests := []struct {
		text     string
		wantType Type
		amount   int
		distance int
		zone     string
	}{
		{"тихо", Quiet, 0, 0, ""},
		{"помолчи пожалуйста", Quiet, 0, 0, ""},
		{"не молчи", Speak, 0, 0, ""},
		{"говори", Speak, 0, 0, ""},
		{"сколько я заработал", Earnings, 0, 0, ""},
		{"хочу заработать 10000 за смену", SetDailyGoal, 10000, 0, ""},
		{"хочу заработать десять тысяч", SetDailyGoal, 10000, 0, ""},
		{"цель пять тысяч", SetDailyGoal, 5000, 0, ""},
		{"цель 7000", SetDailyGoal, 7000, 0, ""},
		{"пропусти", Skip, 0, 0, ""},
		{"дальше", Skip, 0, 0, ""},
		{"не бери", Skip, 0, 0, ""},
		{"бери", Accept, 0, 0, ""},
		{"да", Yes, 0, 0, ""},
		{"нет", No, 0, 0, ""},
		{"спасибо", Thanks, 0, 0, ""},
		{"благодарю", Thanks, 0, 0, ""},
		{"тише", Quiet, 0, 0, ""},
		{"громче", Speak, 0, 0, ""},
		{"возьми заказ", Accept, 0, 0, ""},
		{"ставь четыреста", Bid, 400, 0, ""},
		{"поставь 350 рублей", Bid, 350, 0, ""},
		{"ставь две тысячи", Bid, 2000, 0, ""},
		{"ставь четыреста пятьдесят", Bid, 450, 0, ""},
		{"так четыреста", Bid, 400, 0, ""},
		{"тысяча двести", Bid, 1200, 0, ""},
		{"только от трехсот", SetMinPrice, 300, 0, ""},
		{"только триста рублей", SetMinPrice, 300, 0, ""},
		{"только от три триста рублей", SetMinPrice, 300, 0, ""},
		{"минимум двести пятьдесят", SetMinPrice, 250, 0, ""},
		{"не меньше четыреста пятьдесят", SetMinPrice, 450, 0, ""},
		{"минимум шесть тысяч", SetMinPrice, 6000, 0, ""},
		{"не дальше три три километра", SetMaxPickup, 0, 3000, ""},
		{"сбрось условия", ResetPrefs, 0, 0, ""},
		{"верни настройки как было", ResetPrefs, 0, 0, ""},
		{"от трехсот рублей", SetMinPrice, 300, 0, ""},
		{"минимум 500", SetMinPrice, 500, 0, ""},
		{"не меньше 200 рублей", SetMinPrice, 200, 0, ""},
		{"меньше 300 не беру", SetMinPrice, 300, 0, ""},
		{"хочу 600 рублей в час", SetDesiredEarnings, 600, 0, ""},
		{"желаемый заработок 700", SetDesiredEarnings, 700, 0, ""},
		{"дистанция 5 км", SetMaxDistance, 0, 5000, ""},
		{"минимум три километра", SetMaxPickup, 0, 3000, ""},
		{"не меньше 2 километров", SetMaxPickup, 0, 2000, ""},
		{"минимум 500 метров", SetMaxPickup, 0, 500, ""},
		{"время подачи 5 минут", SetMaxPickup, 0, 1193, ""},
		{"не дальше трех километров", SetMaxPickup, 0, 3000, ""},
		{"не дальше трек километров", SetMaxPickup, 0, 3000, ""},
		{"не дальше 5", SetMaxPickup, 0, 5000, ""},
		{"не более 800 метров", SetMaxPickup, 0, 800, ""},
		{"в область не беру", IgnoreZone, 0, 0, "other"},
		{"игнорируй зону 5", IgnoreZone, 0, 0, "5"},
		{"игнорируй зону пять", IgnoreZone, 0, 0, "5"},
		{"не бери зону пятьдесят три", IgnoreZone, 0, 0, "53"},
		{"не бери зону other", IgnoreZone, 0, 0, "other"},
		{"куда лучше ехать", ZoneAdvice, 0, 0, ""},
		{"где я могу больше заработать", ZoneAdvice, 0, 0, ""},
		{"в каком районе больше денег", ZoneAdvice, 0, 0, ""},
		{"куда поехать за заработком", ZoneAdvice, 0, 0, ""},
		{"где сейчас выгодные заказы", ZoneAdvice, 0, 0, ""},
		{"где много заказов", ZoneAdvice, 0, 0, ""},
		{"что ты умеешь", Help, 0, 0, ""},
		{"", Unknown, 0, 0, ""},
		{"блабла", Unknown, 0, 0, ""},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			got := Parse(tt.text)
			if got.Type != tt.wantType {
				t.Fatalf("type: got %q, want %q (%+v)", got.Type, tt.wantType, got)
			}
			if got.Amount != tt.amount {
				t.Fatalf("amount: got %d, want %d", got.Amount, tt.amount)
			}
			if got.DistanceM != tt.distance {
				t.Fatalf("distance: got %d, want %d", got.DistanceM, tt.distance)
			}
			if got.Zone != tt.zone {
				t.Fatalf("zone: got %q, want %q", got.Zone, tt.zone)
			}
		})
	}
}
