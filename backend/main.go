package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
	"tts-comparision/internal/api"
	"tts-comparision/internal/config"
)

func main() {

	conf := config.MustLoadConf()

	server, err := api.NewServer(conf)
	if err != nil {
		log.Fatalln(err)
	}

	shutdownContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-shutdownContext.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("shutdown backend: %v", err)
		}
	}()
	if err := server.Start(); err != nil {
		log.Fatalf("start backend: %v", err)
	}
}
