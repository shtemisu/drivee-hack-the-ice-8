// Package intent разбирает короткие русские команды водителя.
// Никаких LLM: только нормализация, словари числительных и шаблоны.
package intent

import (
	"strconv"
	"strings"
	"unicode"
)

type Type string

const (
	Unknown            Type = "unknown"
	Accept             Type = "accept"
	Yes                Type = "yes"
	No                 Type = "no"
	Thanks             Type = "thanks"
	Bid                Type = "bid"
	Skip               Type = "skip"
	SetMinPrice        Type = "prefs.min_price"
	SetMaxPickup       Type = "prefs.max_pickup_m"
	SetMaxDistance     Type = "prefs.max_order_distance_m"
	SetDesiredEarnings Type = "prefs.desired_earnings"
	SetDailyGoal       Type = "prefs.daily_goal"
	IgnoreZone         Type = "prefs.ignore_zone"
	ResetPrefs         Type = "prefs.reset"
	Earnings           Type = "earnings"
	Quiet              Type = "quiet"
	Speak              Type = "speak"
	ZoneAdvice         Type = "zone_advice"
	Help               Type = "help"
)

type Intent struct {
	Type      Type   `json:"type"`
	Amount    int    `json:"amount,omitempty"`    // ставка или минимальная цена, ₽
	DistanceM int    `json:"distanceM,omitempty"` // максимальная дистанция, метры
	Zone      string `json:"zone,omitempty"`      // зона для ignore/priority
	Raw       string `json:"raw"`
	// Bare — это просто число без «ставь». Такое число считаем ставкой
	// только при активном заказе; иначе это шум.
	Bare bool `json:"bare,omitempty"`
}

var numberWords = map[string]int{
	"ноль": 0, "нуль": 0,
	"один": 1, "одна": 1, "одно": 1, "одну": 1,
	"два": 2, "две": 2, "двух": 2,
	"три": 3, "трех": 3, "трек": 3, // «трек» — типичная ошибка Vosk
	"четыре": 4, "четырех": 4, "четыри": 4,
	"пять": 5, "пяти": 5,
	"шесть": 6, "шести": 6,
	"семь": 7, "семи": 7,
	"восемь": 8, "восьми": 8,
	"девять": 9, "девяти": 9,
	"десять": 10, "десяти": 10,
	"одиннадцать": 11, "двенадцать": 12, "тринадцать": 13,
	"четырнадцать": 14, "пятнадцать": 15, "шестнадцать": 16,
	"семнадцать": 17, "восемнадцать": 18, "девятнадцать": 19,
	"двадцать": 20, "двадцати": 20,
	"тридцать": 30, "тридцати": 30,
	"сорок": 40, "сорока": 40,
	"пятьдесят": 50, "пятидесяти": 50,
	"шестьдесят": 60, "шестидесяти": 60,
	"семьдесят": 70, "семидесяти": 70,
	"восемьдесят": 80, "восьмидесяти": 80,
	"девяносто": 90, "девяноста": 90,
	"сто": 100, "ста": 100,
	"двести": 200, "двухсот": 200,
	"триста": 300, "трехсот": 300,
	"четыреста": 400, "четырехсот": 400, "четыресто": 400,
	"пятьсот": 500, "пятисот": 500, "пятсот": 500,
	"шестьсот": 600, "шестисот": 600, "шессот": 600,
	"семьсот": 700, "семисот": 700, "семсот": 700,
	"восемьсот": 800, "восьмисот": 800, "восемсот": 800,
	"девятьсот": 900, "девятисот": 900, "девятсот": 900,
	"тысяча": 1000, "тысячи": 1000, "тысяч": 1000, "тыща": 1000,
}

func Parse(raw string) Intent {
	text := normalize(raw)
	result := Intent{Type: Unknown, Raw: raw}
	if text == "" {
		return result
	}

	switch {
	case has(text, "не молчи") || has(text, "говори") || has(text, "включись") ||
		has(text, "громче") || has(text, "погромче"):
		result.Type = Speak
		return result

	case has(text, "тихо") || has(text, "тише") || has(text, "потише") ||
		has(text, "помолчи") || has(text, "замолчи") || has(text, "молчи"):
		result.Type = Quiet
		return result

	case hasAny(text, "спасибо", "благодарю", "благодарствую", "спс"):
		result.Type = Thanks
		return result

	case has(text, "да"):
		result.Type = Yes
		return result

	case has(text, "нет"):
		result.Type = No
		return result

	case strings.Contains(text, "сколько") &&
		(strings.Contains(text, "заработал") || strings.Contains(text, "заработок")):
		result.Type = Earnings
		return result

	case hasAny(text, "сбрось", "сбросить", "отмени условия", "отменить условия",
		"верни настройки", "верни как было", "убери условия", "очисти настройки"):
		result.Type = ResetPrefs
		return result

	// «Цель пять тысяч» — короткая форма, которую водитель говорит чаще
	// полной «цель на смену».
	case has(text, "цель") || hasAny(text, "хочу заработать", "цель на смену", "цель на сегодня"):
		if value, ok := numberAfter(text); ok {
			result.Type = SetDailyGoal
			result.Amount = value
			return result
		}

	case strings.Contains(text, "не беру") &&
		(strings.Contains(text, "меньше") || strings.Contains(text, "дешевле")):
		if value, ok := bestPriceAmount(text); ok {
			result.Type = SetMinPrice
			result.Amount = value
			return result
		}

	case strings.Contains(text, "время подачи") || strings.Contains(text, "подача"):
		if value, ok := numberAfter(text); ok {
			result.Type = SetMaxPickup
			result.DistanceM = pickupMinutesToMeters(value)
			return result
		}

	case strings.Contains(text, "в час") || strings.Contains(text, "желаемый заработок"):
		if value, ok := numberAfter(text); ok {
			result.Type = SetDesiredEarnings
			result.Amount = value
			return result
		}

	case strings.Contains(text, "дистанц") || strings.Contains(text, "поездк"):
		if value, ok := distanceAfter(text); ok {
			result.Type = SetMaxDistance
			result.DistanceM = value
			return result
		}

	case hasAny(text, "не дальше", "не более", "максимум"):
		if value, ok := distanceAfter(text); ok {
			result.Type = SetMaxPickup
			result.DistanceM = value
			return result
		}

	// «Минимум три километра» — это расстояние, а не цена. Без этой
	// проверки фраза уходила в денежную ветку и настройка не менялась.
	case hasAny(text, "минимум", "не меньше") &&
		(strings.Contains(text, "километр") || strings.Contains(text, "метр")):
		if value, ok := distanceAfter(text); ok {
			result.Type = SetMaxPickup
			result.DistanceM = value
			return result
		}

	case hasAny(text, "только от", "минимум", "не меньше"):
		if value, ok := bestPriceAmount(text); ok {
			result.Type = SetMinPrice
			result.Amount = value
			return result
		}

	// STT small-модель часто проглатывает «от»: «только триста рублей».
	// «от» проверяем как отдельное слово, иначе «заработать»/«заработком»
	// ложно матчатся и switch завершается раньше семантических вопросов.
	case (strings.Contains(text, "только") || has(text, "от")) &&
		strings.Contains(text, "руб") &&
		!hasAny(text, "ставь", "поставь", "предложи", "ставка"):
		if value, ok := bestPriceAmount(text); ok {
			result.Type = SetMinPrice
			result.Amount = value
			return result
		}

	case hasAny(text, "игнорируй", "исключи", "в область не беру") ||
		(strings.Contains(text, "не бери") &&
			(strings.Contains(text, "зон") || strings.Contains(text, "област"))):
		result.Type = IgnoreZone
		result.Zone = zoneAfter(text)
		return result

	case hasAny(text, "ставь", "поставь", "предложи", "ставка"):
		result.Type = Bid
		if value, ok := numberAfter(text); ok {
			result.Amount = value
		}
		return result

	case hasAny(text, "пропусти", "пропускай", "пропуск", "следующий", "дальше", "не бери"):
		result.Type = Skip
		return result

	case hasAny(text, "бери", "возьми", "беру", "принимаю", "согласен"):
		result.Type = Accept
		return result

	case strings.Contains(text, "куда") &&
		(strings.Contains(text, "ехать") || strings.Contains(text, "сместиться")):
		result.Type = ZoneAdvice
		return result

	// Семантические вопросы: «где я могу больше заработать»,
	// «в каком районе больше денег», «куда поехать за заработком».
	case hasAny(text, "где", "куда", "какой район", "какую зону",
		"в каком районе", "в какой зоне", "в какую зону") &&
		hasAny(text, "заработать", "заработ", "заработок", "больше денег", "доход",
			"прибыль", "выгодн", "спрос", "больше заказов"):
		result.Type = ZoneAdvice
		return result

	case hasAny(text,
		"где лучше", "куда лучше",
		"где выгодные", "где выгодно", "где сейчас выгодные",
		"где много заказов", "где больше заказов", "где сейчас много заказов",
		"где спрос", "где сейчас спрос", "где сейчас больше"):
		result.Type = ZoneAdvice
		return result

	case hasAny(text, "помощь", "что ты умеешь", "команды"):
		result.Type = Help
		return result
	}

	// STT может потерять глагол («ставь» -> «так»), но число обычно
	// остаётся. Короткая фраза с числом — это ставка.
	if value, ok := numberAfter(text); ok {
		result.Type = Bid
		result.Amount = value
		result.Bare = true
	}

	return result
}

func normalize(text string) string {
	text = strings.ToLower(strings.ReplaceAll(text, "ё", "е"))
	var builder strings.Builder
	lastSpace := true
	for _, r := range text {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
			lastSpace = false
		case !lastSpace:
			builder.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(builder.String())
}

func has(text, phrase string) bool {
	return strings.Contains(" "+text+" ", " "+phrase+" ")
}

func hasAny(text string, phrases ...string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

func numberAfter(text string) (int, bool) {
	value, _, _, ok := findNumber(strings.Fields(text))
	return value, ok
}

func distanceAfter(text string) (int, bool) {
	words := strings.Fields(text)
	value, _, end, ok := findNumber(words)
	if !ok {
		return 0, false
	}

	unit := ""
	if end < len(words) {
		unit = words[end]
	}

	switch {
	case strings.HasPrefix(unit, "км") || strings.HasPrefix(unit, "километр"):
		return value * 1000, true
	case strings.HasPrefix(unit, "метр") || unit == "м":
		return value, true
	case value > 0 && value < 100:
		// «не дальше 3» — почти всегда километры.
		return value * 1000, true
	default:
		return value, true
	}
}

func pickupMinutesToMeters(minutes int) int {
	if minutes <= 0 {
		return 0
	}
	// Обратная формула калибровки подачи: pickup_s = 128.84 + 0.143495·м.
	value := (float64(minutes)*60 - 128.84) / 0.143495
	if value <= 0 {
		return 0
	}
	return int(value + 0.5)
}

func zoneAfter(text string) string {
	words := strings.Fields(text)
	for i, word := range words {
		switch word {
		case "зону", "зона", "зоны", "зон":
			if i+1 >= len(words) {
				continue
			}
			if zone, ok := normalizeZoneWords(words[i+1:]); ok {
				return zone
			}
		}
	}
	if strings.Contains(text, "област") || strings.Contains(text, "друг") {
		return "other"
	}
	return ""
}

// normalizeZoneWords превращает числительное после «зону» в id зоны.
// Vosk с грамматикой произносит зоны словами («зону пять»), а заказы
// хранят числовые id («5») — без перевода команда игнорирования не работает.
func normalizeZoneWords(words []string) (string, bool) {
	if len(words) == 0 {
		return "", false
	}
	first := words[0]
	if first == "other" || strings.HasPrefix(first, "друг") {
		return "other", true
	}

	var parts []int
	for _, word := range words {
		value, ok := numberValue(word)
		if !ok {
			break
		}
		parts = append(parts, value)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strconv.Itoa(groupTotal(parts)), true
}

// findNumber ищет первое числительное и склеивает составные:
// «четыреста пятьдесят» -> 450, «две тысячи» -> 2000.
func findNumber(words []string) (value, start, end int, ok bool) {
	for i, word := range words {
		if !isNumberWord(word) {
			continue
		}

		total, current := 0, 0
		j := i
		for ; j < len(words); j++ {
			v, isNumber := numberValue(words[j])
			if !isNumber {
				break
			}
			if v == 1000 {
				if current == 0 {
					current = 1
				}
				total += current * 1000
				current = 0
				continue
			}
			current += v
		}
		// STT иногда повторяет число: «три три километра» — это 3, не 6.
		if j-i >= 2 {
			first, _ := numberValue(words[i])
			repeated := true
			for k := i + 1; k < j; k++ {
				value, _ := numberValue(words[k])
				if value != first {
					repeated = false
					break
				}
			}
			if repeated {
				return first, i, j, true
			}
		}
		return total + current, i, j, true
	}
	return 0, 0, 0, false
}

// BidCandidates разбирает все числительные в фразе. Vosk иногда
// склеивает лишние числа («четыре четыреста триста»), поэтому для
// ставки нужен не один общий результат, а набор вариантов: полная
// сумма и отдельные числа. Диспетчер выберет подходящий по цене заказа.
func BidCandidates(raw string) []int {
	var out []int
	for _, parts := range numberGroups(raw) {
		out = append(out, groupTotal(parts))
		out = append(out, parts...)
	}
	return out
}

// numberGroups разбивает фразу на непрерывные группы числительных.
func numberGroups(raw string) [][]int {
	words := strings.Fields(normalize(raw))
	var groups [][]int
	for i := 0; i < len(words); {
		if !isNumberWord(words[i]) {
			i++
			continue
		}

		var parts []int
		j := i
		for ; j < len(words) && isNumberWord(words[j]); j++ {
			value, _ := numberValue(words[j])
			parts = append(parts, value)
		}
		groups = append(groups, parts)
		i = j
	}
	return groups
}

// groupTotal склеивает компоненты одной группы: «двести пятьдесят» -> 250,
// «одна тысяча двести» -> 1200.
func groupTotal(parts []int) int {
	total, current := 0, 0
	for _, value := range parts {
		if value == 1000 {
			if current == 0 {
				current = 1
			}
			total += current * 1000
			current = 0
			continue
		}
		current += value
	}
	return total + current
}

// wellFormedNumber проверяет, что числительное записано по-русски без
// шума: разряды идут по убыванию («двести пятьдесят»), а не склеены
// случайно («три триста»).
func wellFormedNumber(parts []int) bool {
	thousand := -1
	for i, value := range parts {
		if value != 1000 {
			continue
		}
		if thousand >= 0 {
			return false
		}
		thousand = i
	}
	if thousand < 0 {
		return wellFormedBelow1000(parts)
	}
	if thousand > 0 && !wellFormedBelow1000(parts[:thousand]) {
		return false
	}
	return wellFormedBelow1000(parts[thousand+1:])
}

func wellFormedBelow1000(parts []int) bool {
	stage := 4 // 4 — начало, 3 — сотни, 2 — десятки, 1 — единицы
	for _, value := range parts {
		var next int
		switch {
		case value >= 100 && value <= 900 && value%100 == 0:
			next = 3
		case value >= 20 && value <= 90 && value%10 == 0:
			next = 2
		case value >= 1 && value <= 19:
			next = 1
		default:
			return false
		}
		if next >= stage {
			return false
		}
		stage = next
	}
	return true
}

// bestPriceAmount выбирает правдоподобную цену из числительного.
// Сначала — цельная запись числа («двести пятьдесят» -> 250): иначе
// эвристика «круглой сотни» занизила бы её до 200. Для шумной склейки
// («три триста» -> 300, а не 303) работает запасной разбор.
func bestPriceAmount(raw string) (int, bool) {
	for _, parts := range numberGroups(raw) {
		total := groupTotal(parts)
		if total >= 50 && total <= 100_000 && wellFormedNumber(parts) {
			return total, true
		}
	}

	best100, best10, fallback := 0, 0, 0
	for _, value := range BidCandidates(raw) {
		if value < 50 || value > 5000 {
			continue
		}
		if value > fallback {
			fallback = value
		}
		if value%100 == 0 && value > best100 {
			best100 = value
		}
		if value%10 == 0 && value > best10 {
			best10 = value
		}
	}
	if best100 > 0 {
		return best100, true
	}
	if best10 > 0 {
		return best10, true
	}
	return fallback, fallback > 0
}

func isNumberWord(word string) bool {
	_, ok := numberValue(word)
	return ok
}

func numberValue(word string) (int, bool) {
	if value, err := strconv.Atoi(word); err == nil {
		return value, true
	}
	value, ok := numberWords[word]
	return value, ok
}
