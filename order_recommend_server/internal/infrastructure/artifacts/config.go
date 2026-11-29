package artifacts

type PickupConfig struct {
	InterceptS float64 `json:"intercept_s"`
	SlopeSPerM float64 `json:"slope_s_per_m"`
	MinS       float64 `json:"min_s"`
	MaxS       float64 `json:"max_s"`
}

type IdleConfig struct {
	MinS float64 `json:"min_s"`
	MaxS float64 `json:"max_s"`
}

type Config struct {
	PriceRatioThreshold float64      `json:"price_ratio_threshold"`
	RateThresholdMode   string       `json:"rate_threshold_mode"`
	RateP40Global       float64      `json:"rate_p40_global"`
	RateP60Global       float64      `json:"rate_p60_global"`
	Pickup              PickupConfig `json:"pickup_calibration"`
	Idle                IdleConfig   `json:"idle"`
	NotificationTTLS    int          `json:"notification_ttl_s"`
}

type group struct {
	zone string
	dow  int
	slot int
}
