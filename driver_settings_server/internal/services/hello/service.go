package hello

import "context"

type Service struct{}

func New() *Service {
	return &Service{}
}

func (s *Service) Hello(_ context.Context, name string) (string, error) {
	if name == "" {
		name = "world"
	}

	return "hello, " + name, nil
}
