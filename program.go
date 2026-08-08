package main

import (
	"clash_sing_service/interval"
	"log"
	"os"

	"github.com/kardianos/service"
)

type Program struct {
	config *interval.Config
	api    *interval.API
}

func (p *Program) Start(srv service.Service) error {
	p.api = interval.NewAPI(srv, p.config)
	if err := p.api.Start(); err != nil {
		return err
	}
	if err := interval.SaveConfig(p.config); err != nil {
		return err
	}
	return nil
}
func (p *Program) Stop(srv service.Service) error {
	if p.api != nil {
		if err := p.api.Stop(); err != nil {
			return err
		}
	}
	return nil
}
func (p *Program) initLogger(logger *os.File) error {
	if logger != nil {
		os.Stderr = logger
		os.Stdout = logger
		log.SetOutput(logger)
	}
	return nil
}

func newService(config *interval.Config, logger *os.File) (service.Service, error) {
	prg := &Program{
		config: config,
	}
	if err := prg.initLogger(logger); err != nil {
		return nil, err
	}
	cfg := interval.BuildServiceConfig(*config)
	srv, err := service.New(prg, cfg)
	if err != nil {
		return nil, err
	}
	return srv, nil
}
