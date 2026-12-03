package usecase

import "personal-ai-assistant/internal/domain"

// cloneSettings копирует срезы, чтобы сессии и диспетчер не делили
// изменяемые массивы с провайдером настроек.
func cloneSettings(s domain.DriverSettings) domain.DriverSettings {
	s.IgnoreZones = append([]string(nil), s.IgnoreZones...)
	s.PriorityZones = append([]string(nil), s.PriorityZones...)
	return s
}
