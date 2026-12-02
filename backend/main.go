package main

import (
	"log"
	"tts-comparision/internal/api"
	"tts-comparision/internal/config"
)

func main() {

	conf := config.MustLoadConf()

	server, err := api.NewServer(conf)
	if err != nil {
		log.Fatalln(err)
	}

	server.Start()
}
