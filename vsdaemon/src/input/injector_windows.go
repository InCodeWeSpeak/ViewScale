package input

import ()

func NewLocalInjector() (Injector, error) { return &screenInjector{}, nil }
