package save_settings

type Settings struct {
	MinPrice             *int32
	DesiredIncomePerHour *int32
	MaxOrderDistanceKm   *float64
	MaxPickupDistanceKm  *float64
	PriorityZoneIDs      []int64
	IgnoredZoneIDs       []int64
}
